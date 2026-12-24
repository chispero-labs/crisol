// Package config defines the agents crisol can run.
//
// Configuration is read only from the user's home folder. It is never read
// from a project: the sandboxed agent can write there, so a project file could
// be used to weaken its own sandbox.
package config

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

//go:embed claude-acp.sh
var claudeACPInstall string

// Agent describes how to run one agent.
type Agent struct {
	// Sandbox is an sbx built-in agent name or kit reference.
	Sandbox string `toml:"sandbox"`
	// Command starts the terminal UI. Empty uses the sandbox's own command.
	Command []string `toml:"command"`
	// ACP starts the agent as an ACP server on stdin/stdout.
	ACP []string `toml:"acp"`
	// Install is a shell script run inside the sandbox before the agent
	// starts. It must be quick when there is nothing to do.
	Install string `toml:"install"`
	// Mounts are extra HOST:TARGET folders, read-only unless they end in :rw.
	Mounts []string `toml:"mounts"`
}

// Config is the user's configuration merged over the built-in agents.
type Config struct {
	CPUs   int              `toml:"cpus"`
	Memory string           `toml:"memory"`
	Agents map[string]Agent `toml:"agents"`
}

// Dir is the folder that holds crisol's configuration.
func Dir() (string, error) {
	if d := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(d) {
		return filepath.Join(d, "crisol"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "crisol"), nil
}

func builtin() map[string]Agent {
	return map[string]Agent{
		"claude": {
			Sandbox: "claude",
			ACP:     []string{"/home/agent/.local/share/claude-agent-acp/claude-agent-acp"},
			Install: claudeACPInstall,
		},
		"copilot":  {Sandbox: "copilot", ACP: []string{"copilot", "--acp"}},
		"kiro":     {Sandbox: "kiro", ACP: []string{"kiro-cli", "acp"}},
		"opencode": {Sandbox: "opencode", ACP: []string{"opencode", "acp"}},
	}
}

var agentName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,18}[a-z0-9])?$`)

// Load reads config.toml from dir. A missing file means defaults.
func Load(dir string) (*Config, error) {
	path := filepath.Join(dir, "config.toml")
	var user Config
	meta, err := toml.DecodeFile(path, &user)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if extra := meta.Undecoded(); len(extra) > 0 {
		return nil, fmt.Errorf("%s: unknown setting %q", path, extra[0].String())
	}
	cfg := &Config{CPUs: 4, Memory: "8g", Agents: builtin()}
	if user.CPUs < 0 {
		return nil, fmt.Errorf("%s: cpus must be positive", path)
	}
	if user.CPUs > 0 {
		cfg.CPUs = user.CPUs
	}
	if user.Memory != "" {
		cfg.Memory = user.Memory
	}
	for name, u := range user.Agents {
		if !agentName.MatchString(name) {
			return nil, fmt.Errorf("%s: invalid agent name %q (use up to 20 of a-z, 0-9 and -)", path, name)
		}
		a := cfg.Agents[name]
		if u.Sandbox != "" {
			a.Sandbox = u.Sandbox
		}
		if len(u.Command) > 0 {
			a.Command = u.Command
		}
		if len(u.ACP) > 0 {
			a.ACP = u.ACP
		}
		if u.Install != "" {
			a.Install = u.Install
		}
		a.Mounts = append(a.Mounts, u.Mounts...)
		if a.Sandbox == "" {
			a.Sandbox = "shell"
		}
		cfg.Agents[name] = a
	}
	return cfg, nil
}

// Names lists the configured agents in order.
func (c *Config) Names() []string {
	return slices.Sorted(maps.Keys(c.Agents))
}

// MountArg converts a configured mount to sbx's PATH:TARGET[:ro] form.
func MountArg(m string) (string, error) {
	rest, writable := strings.CutSuffix(m, ":rw")
	rest = strings.TrimSuffix(rest, ":ro")
	host, target, ok := strings.Cut(rest, ":")
	if !ok || !strings.HasPrefix(target, "/") || strings.Contains(target, ":") {
		return "", fmt.Errorf("invalid mount %q: use HOST:/absolute/target, optionally ending in :rw", m)
	}
	if host == "~" || strings.HasPrefix(host, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		host = filepath.Join(home, host[1:])
	}
	if !filepath.IsAbs(host) {
		return "", fmt.Errorf("invalid mount %q: the host path must be absolute or start with ~/", m)
	}
	if _, err := os.Stat(host); err != nil {
		return "", fmt.Errorf("mount %q: %w", m, err)
	}
	arg := host + ":" + target
	if !writable {
		arg += ":ro"
	}
	return arg, nil
}
