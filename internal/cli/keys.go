package cli

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/chispero-labs/crisol/internal/config"
)

const (
	keyUsage   = "usage: crisol key ls, crisol key add <provider> [name] or crisol key rm <provider> [name]"
	defaultKey = "default"
	planKey    = "plan" // from signing in with a browser
)

// keyStore maps providers to key names to placeholders. sbx has the real keys;
// a sandbox can use only those whose placeholder it is given.
type keyStore map[string]map[string]string

func (a *app) keysPath() string { return filepath.Join(a.confDir, "keys.json") }

func (a *app) loadKeys() (keyStore, error) {
	s := keyStore{}
	data, err := os.ReadFile(a.keysPath())
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", a.keysPath(), err)
	}
	return s, nil
}

func (a *app) saveKeys(s keyStore) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(a.confDir, 0o700); err != nil {
		return err
	}
	tmp := a.keysPath() + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, a.keysPath())
}

// pick returns the placeholder of the chosen key, or "" for none. It never
// guesses between keys, because they may bill different accounts.
func (s keyStore) pick(provider, choice string) (string, error) {
	keys := s[provider]
	switch {
	case choice == config.Subscription:
		return "", nil
	case choice != "":
		if keys[choice] == "" {
			return "", fmt.Errorf("there is no %s key named %q; add it with: crisol key add %[1]s %[2]s", provider, choice)
		}
		return keys[choice], nil
	case keys[defaultKey] != "":
		return keys[defaultKey], nil
	case len(keys) > 1:
		return "", fmt.Errorf("you have several %s keys (%s); choose one in config.toml, such as:\n[providers]\n%[1]s = %[3]q",
			provider, strings.Join(slices.Sorted(maps.Keys(keys)), ", "), slices.Min(slices.Collect(maps.Keys(keys))))
	}
	for _, p := range keys {
		return p, nil
	}
	return "", nil
}

// useKeys gives the target the chosen key of each provider its agent uses.
func (a *app) useKeys(t *target) error {
	store, err := a.loadKeys()
	if err != nil {
		return err
	}
	choices := a.cfg.ChoicesFor(t.agent)
	t.agent.Network = slices.Clone(t.agent.Network)
	for _, name := range slices.Sorted(maps.Keys(choices)) {
		placeholder, err := store.pick(name, choices[name])
		if err != nil {
			return err
		}
		if placeholder == "" {
			continue
		}
		p := config.Providers[name]
		t.env = append(append(t.env, p.Env+"="+placeholder), p.Extra...)
		for _, h := range p.Hosts {
			if !slices.Contains(t.agent.Network, h+":443") {
				t.agent.Network = append(t.agent.Network, h+":443")
			}
		}
	}
	return nil
}

func (a *app) key(args []string) error {
	if len(args) == 1 && args[0] == "ls" {
		return a.listKeys()
	}
	if len(args) < 2 || len(args) > 3 || args[0] != "add" && args[0] != "rm" {
		return errors.New(keyUsage)
	}
	provider, name := args[1], defaultKey
	if _, ok := config.Providers[provider]; !ok {
		return fmt.Errorf("unknown provider %q; choose from %s", provider, strings.Join(config.ProviderNames(), ", "))
	}
	if len(args) == 3 {
		name = args[2]
	}
	if err := config.CheckKeyName(name); err != nil {
		return err
	}
	if args[0] == "rm" {
		return a.removeKey(provider, name)
	}
	return a.addKey(provider, name)
}

func (a *app) listKeys() error {
	store, err := a.loadKeys()
	if err != nil {
		return err
	}
	if len(store) == 0 {
		fmt.Println("No API keys. Add one with: crisol key add <provider> [name]")
		return nil
	}
	for _, p := range slices.Sorted(maps.Keys(store)) {
		fmt.Printf("%-10s %s\n", p, strings.Join(slices.Sorted(maps.Keys(store[p])), ", "))
	}
	return nil
}

// addKey asks for a key and stores it, or replaces the one with the same name.
func (a *app) addKey(provider, name string) error {
	p := config.Providers[provider]
	fmt.Printf("Adding the %s key %q. Get one %s\n", provider, name, p.Help)
	return a.storeKey(provider, name, func(placeholder string) error {
		return a.sbx.StoreKey(placeholder, p.Hosts).Run()
	})
}

// addPlanKey signs in with the browser and stores the key that this creates.
func (a *app) addPlanKey(provider string) error {
	p := config.Providers[provider]
	key, err := newSignIn(p.Console).key(context.Background(), os.Stdout)
	if err != nil {
		return err
	}
	return a.storeKey(provider, planKey, func(placeholder string) error {
		return a.sbx.StoreKeyValue(placeholder, p.Hosts, key)
	})
}

func (a *app) storeKey(provider, name string, save func(placeholder string) error) error {
	store, err := a.loadKeys()
	if err != nil {
		return err
	}
	placeholder := store[provider][name]
	if placeholder == "" {
		placeholder = "crisol-" + provider + "-" + name + "-" + strings.ToLower(rand.Text())
	}
	if err := save(placeholder); err != nil {
		return err
	}
	if store[provider] == nil {
		store[provider] = map[string]string{}
	}
	store[provider][name] = placeholder
	if err := a.saveKeys(store); err != nil {
		return fmt.Errorf("sbx has the key, but crisol could not record it: %w\nto undo, run: sbx secret rm --placeholder %s", err, placeholder)
	}
	fmt.Println("The key is kept on this computer. Sandboxes only see a placeholder.")
	if got, err := store.pick(provider, a.cfg.Providers[provider]); err != nil || got != placeholder {
		fmt.Printf("To use it by default, put this in %s:\n[providers]\n%s = %q\n", filepath.Join(a.confDir, "config.toml"), provider, name)
	}
	return nil
}

func (a *app) removeKey(provider, name string) error {
	store, err := a.loadKeys()
	if err != nil {
		return err
	}
	placeholder := store[provider][name]
	if placeholder == "" {
		return fmt.Errorf("there is no %s key named %q; see crisol key ls", provider, name)
	}
	if err := a.sbx.DeleteKey(placeholder); err != nil {
		return err
	}
	delete(store[provider], name)
	if len(store[provider]) == 0 {
		delete(store, provider)
	}
	return a.saveKeys(store)
}
