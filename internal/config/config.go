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

//go:embed lumo.sh
var lumoInstall string

//go:embed mistral.sh
var mistralInstall string

// claudeACPKit is Docker's kit with the ACP adapter for Claude, 0.120.1. The
// digest keeps the content fixed, because tags can move.
const claudeACPKit = "docker.io/sbx/claude-acp@sha256:8b321f7b1e82f5ecb2e589dd7aa1f771304859f1dcb18f2bd2a9699323170c48"

// claudeACP also finds the adapter that crisol 0.1.0 installed itself, because
// kits only apply to sandboxes created with them.
const claudeACP = `a=claude-agent-acp
command -v "$a" >/dev/null || a="$HOME/.local/share/claude-agent-acp/claude-agent-acp"
command -v "$a" >/dev/null && exec "$a"
echo "crisol: sandbox $SANDBOX_NAME was made by an older crisol and has no ACP adapter; recreate it (see Troubleshooting in the README)" >&2
exit 1`

// Agent describes how to run one agent.
type Agent struct {
	// Sandbox is an sbx built-in agent name or kit reference.
	Sandbox string `toml:"sandbox"`
	// Kits are mixin kits added when the sandbox is created.
	Kits []string `toml:"kits"`
	// Command starts the terminal UI. Empty uses the sandbox's own command.
	Command []string `toml:"command"`
	// ACP starts the agent as an ACP server on stdin/stdout.
	ACP []string `toml:"acp"`
	// Install is a shell script run inside the sandbox before the agent
	// starts. It must be quick when there is nothing to do.
	Install string `toml:"install"`
	// Network lists extra hosts the agent needs, such as api.example.com:443.
	// Only this agent's sandboxes can reach them.
	Network []string `toml:"network"`
	// Login signs in interactively inside the sandbox.
	Login []string `toml:"login"`
	// Status exits with 0 inside the sandbox when the agent is signed in.
	Status []string `toml:"status"`
	// Secret is the sbx service whose login is kept on the host.
	Secret string `toml:"-"`
	// SecretCommand prints a host login that can be linked as Secret.
	SecretCommand string `toml:"-"`
	// Key is an API key that can be kept on the host for all sandboxes.
	Key *Key `toml:"-"`
	// Secrets adds to the shared ones, or replaces them. An empty command
	// leaves a shared one out.
	Secrets map[string]string `toml:"secrets"`
	// Mode is when Claude asks for permission: auto, ask or skip. Empty leaves
	// it to the sandbox and the editor.
	Mode string `toml:"mode"`
	// Mounts are extra HOST:TARGET folders, read-only unless they end in :rw.
	Mounts []string `toml:"mounts"`
}

// Key describes an API key that sbx adds to an agent's requests. The agent only
// sees a placeholder, in Env.
type Key struct {
	Env   string
	Hosts []string
	// Help tells the user where to get the key.
	Help string
}

// modes are Claude's names for the values of Mode.
var modes = map[string]string{"auto": "auto", "ask": "default", "skip": "bypassPermissions"}

// PermissionMode returns Claude's name for the agent's Mode, or "".
func (a Agent) PermissionMode() string { return modes[a.Mode] }

// Config is the user's configuration merged over the built-in agents.
type Config struct {
	CPUs   int    `toml:"cpus"`
	Memory string `toml:"memory"`
	// ShareClaude lists the parts of ~/.claude that Claude's sandboxes can read.
	ShareClaude []string `toml:"share_claude"`
	// ShareGit gives sandboxes the user's Git identity, preferences and global
	// ignore file, but no credentials.
	ShareGit bool `toml:"share_git"`
	// Secrets maps sbx services, such as github, to host commands that print
	// a login. Every agent's sandboxes can use them, without seeing them.
	Secrets map[string]string `toml:"secrets"`
	Agents  map[string]Agent  `toml:"agents"`
}

// Shareable are the parts of ~/.claude that may be shared. Conversations,
// file history and pasted text are left out on purpose: they would let an
// agent in one project read all the others.
var Shareable = []string{"skills", "commands", "agents", "plugins", "settings"}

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
			Kits:    []string{claudeACPKit},
			ACP:     []string{"sh", "-c", claudeACP},
			Login:   []string{"claude", "auth", "login"},
			Mode:    "auto",
			Secret:  "anthropic",
		},
		"copilot": {
			Sandbox: "copilot",
			ACP:     []string{"copilot", "--acp"},
			// Not "github": sbx sends that one to GitHub itself, for git and gh,
			// and not to Copilot's servers.
			Secret:        "copilot",
			SecretCommand: "gh auth token",
		},
		"kiro": {
			Sandbox: "kiro",
			ACP:     []string{"kiro-cli", "acp"},
			Login:   []string{"kiro-cli", "login", "--use-device-flow"},
			Status:  []string{"kiro-cli", "whoami"},
			// Kiro tries its service in each region to find the key's account.
			Network: []string{"**.kiro.dev:443"},
			Key: &Key{
				Env:   "KIRO_API_KEY",
				Hosts: []string{"**.kiro.dev"},
				Help:  "in your account at https://app.kiro.dev (needs a paid plan)",
			},
		},
		"opencode": {
			Sandbox: "opencode",
			ACP:     []string{"opencode", "acp"},
			// Docker's kit allows OpenCode's other main providers, not Mistral.
			Network: []string{"api.mistral.ai:443"},
			Login:   []string{"opencode", "auth", "login"},
		},
		"lumo": {
			Sandbox: "shell",
			Command: []string{"lumo"},
			ACP:     []string{"lumo", "acp"},
			Install: lumoInstall,
			Network: []string{"lumo.protondownload.com:443", "lumo.proton.me:443", "lumo-api.proton.me:443", "account.proton.me:443"},
			Login:   []string{"lumo", "login", "--no-browser"},
			// Lumo lists models on one host and chats on the other.
			Key: &Key{
				Env:   "LUMO_API_KEY",
				Hosts: []string{"lumo.proton.me", "lumo-api.proton.me"},
				Help:  "in Lumo on the web, under API > Manage keys, or with: lumo keys create crisol --days 365",
			},
			// whoami succeeds even when signed out.
			Status: []string{"sh", "-c", "! lumo whoami | grep -q 'Not signed in'"},
		},
		// Vibe's default browser login waits on a local address that the host's
		// browser cannot reach, so use its link-and-code login.
		"mistral": {
			Sandbox: "shell",
			Command: []string{"env", "VIBE_CLI_OIDC_FLOW=device", "vibe"},
			ACP:     []string{"env", "VIBE_CLI_OIDC_FLOW=device", "vibe-acp"},
			Install: mistralInstall,
			Network: []string{"**.mistral.ai:443"},
			Login:   []string{"env", "VIBE_CLI_OIDC_FLOW=device", "vibe", "--setup"},
			Key: &Key{
				Env: "MISTRAL_API_KEY",
				// Models, settings that an organization manages, and the plan.
				Hosts: []string{"api.mistral.ai", "chat.mistral.ai", "console.mistral.ai"},
				Help:  "at https://console.mistral.ai/api-keys",
			},
		},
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
	cfg := &Config{CPUs: 4, Memory: "8g", ShareClaude: Shareable, ShareGit: true, Agents: builtin(), Secrets: user.Secrets}
	if meta.IsDefined("share_git") {
		cfg.ShareGit = user.ShareGit
	}
	if user.CPUs < 0 {
		return nil, fmt.Errorf("%s: cpus must be positive", path)
	}
	if user.CPUs > 0 {
		cfg.CPUs = user.CPUs
	}
	if user.Memory != "" {
		cfg.Memory = user.Memory
	}
	if meta.IsDefined("share_claude") {
		for _, v := range user.ShareClaude {
			if !slices.Contains(Shareable, v) {
				return nil, fmt.Errorf("%s: share_claude cannot include %q; choose from %s", path, v, strings.Join(Shareable, ", "))
			}
		}
		cfg.ShareClaude = user.ShareClaude
	}
	for name, u := range user.Agents {
		if !agentName.MatchString(name) {
			return nil, fmt.Errorf("%s: invalid agent name %q (use up to 20 of a-z, 0-9 and -)", path, name)
		}
		a := cfg.Agents[name]
		if u.Sandbox != "" && u.Sandbox != a.Sandbox {
			// The built-in kits may not fit another sandbox.
			a.Sandbox, a.Kits = u.Sandbox, nil
		}
		a.Kits = append(a.Kits, u.Kits...)
		if len(u.Command) > 0 {
			a.Command = u.Command
		}
		if len(u.ACP) > 0 {
			a.ACP = u.ACP
		}
		if len(u.Login) > 0 {
			// A custom login replaces the built-in one completely.
			a.Login, a.Secret, a.SecretCommand, a.Key = u.Login, "", "", nil
		}
		if len(u.Status) > 0 {
			a.Status = u.Status
		}
		if u.Install != "" {
			a.Install = u.Install
		}
		a.Secrets = u.Secrets
		a.Network = append(a.Network, u.Network...)
		a.Mounts = append(a.Mounts, u.Mounts...)
		if a.Sandbox == "" {
			a.Sandbox = "shell"
		}
		if u.Mode != "" {
			a.Mode = u.Mode
		} else if len(a.Command) > 0 || a.Sandbox != "claude" {
			a.Mode = "" // The default is only for Claude as crisol starts it.
		}
		if a.Mode != "" {
			switch {
			case modes[a.Mode] == "":
				return nil, fmt.Errorf("%s: agent %s: mode must be auto, ask or skip, not %q", path, name, a.Mode)
			case a.Sandbox != "claude":
				return nil, fmt.Errorf("%s: agent %s: mode works only for Claude", path, name)
			case len(a.Command) > 0:
				return nil, fmt.Errorf("%s: agent %s: set mode or command, not both", path, name)
			}
		}
		cfg.Agents[name] = a
	}
	return cfg, nil
}

// SecretsFor returns the logins that an agent's sandboxes get.
func (c *Config) SecretsFor(a Agent) map[string]string {
	all := map[string]string{}
	maps.Copy(all, c.Secrets)
	maps.Copy(all, a.Secrets)
	maps.DeleteFunc(all, func(_, command string) bool { return command == "" })
	return all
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
