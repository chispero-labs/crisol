package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// sharedGit are the Git preferences that make sense inside a sandbox. Left
// out are credentials, signing, hooks, aliases and anything else that runs
// host programs or may hold secrets.
var sharedGit = []string{"init.defaultBranch", "pull.rebase", "pull.ff", "push.default", "push.autoSetupRemote",
	"fetch.prune", "rebase.autoStash", "rebase.autoSquash", "merge.conflictStyle", "diff.algorithm", "rerere.enabled"}

// shareGit returns a script that gives the sandbox's Git the user's identity,
// preferences and global ignore file.
//
// The files are not mounted: they can hold secrets, and may choose the identity
// by repository through other files. Git resolves that here instead.
func shareGit(project string) string {
	var b strings.Builder
	set := func(key, value string) {
		if value != "" {
			fmt.Fprintf(&b, "  git config --global %s %s\n", key, quote(value))
		}
	}
	b.WriteString("if command -v git >/dev/null; then\n  :\n")
	for _, k := range []string{"user.name", "user.email"} {
		set(k, gitConfig("-C", project, "config", "--get", k))
	}
	// Only the user's own config from here on: the agent can edit the
	// project's, and could point the ignore file at a private one.
	for _, k := range sharedGit {
		set(k, gitConfig("config", "--global", "--includes", "--get", k))
	}
	if ignore := gitIgnore(); ignore != "" {
		fmt.Fprintf(&b, `  f=$(git config --global --type=path core.excludesFile)
  if [ -z "$f" ]; then f="$HOME/.config/git/ignore"; mkdir -p "${f%%/*}"; fi
  touch "$f"
  t=$(mktemp) && sed '/^# >>> crisol$/,/^# <<< crisol$/d' "$f" >"$t" &&
    printf '# >>> crisol\n%%s\n# <<< crisol\n' %s >>"$t" && cat "$t" >"$f"
  rm -f "$t"
`, quote(ignore))
	}
	b.WriteString("fi\n")
	return b.String()
}

// githubOverHTTPS makes Git use the GitHub login, which sbx adds to HTTPS
// requests, for SSH addresses too. Sandboxes have no SSH keys.
const githubOverHTTPS = `if command -v git >/dev/null; then
  k=url.https://github.com/.insteadOf
  git config --global --replace-all "$k" git@github.com:
  git config --global --add "$k" ssh://git@github.com/
fi
`

func gitConfig(args ...string) string {
	out, err := exec.Command("git", args...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func gitIgnore() string {
	path := gitConfig("config", "--global", "--includes", "--type=path", "--get", "core.excludesFile")
	if path == "" {
		dir := os.Getenv("XDG_CONFIG_HOME")
		if dir == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return ""
			}
			dir = filepath.Join(home, ".config")
		}
		path = filepath.Join(dir, "git", "ignore")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}
