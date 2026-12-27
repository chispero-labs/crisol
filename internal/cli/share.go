package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// sharedSettings are the Claude settings that make sense inside a sandbox.
// Hooks, status lines and environment variables belong to the host: they run
// host programs or may hold secrets.
var sharedSettings = []string{"model", "modelSettings", "effortLevel", "language", "outputStyle", "theme", "enabledPlugins"}

// shareClaude returns the read-only mounts for the chosen parts of ~/.claude
// and a script that connects them to the sandbox's own ~/.claude.
//
// sbx reserves the sandbox's ~/.claude, and plugins record absolute paths, so
// each folder is mounted at its host path and linked from there.
func shareClaude(parts []string) (mounts []string, script string, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, "", err
	}
	dir := filepath.Join(home, ".claude")
	for _, p := range parts {
		if p == "settings" {
			continue
		}
		target := filepath.Join(dir, p)
		real, err := filepath.EvalSymlinks(target)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, "", err
		}
		if strings.Contains(real+target, ":") {
			return nil, "", fmt.Errorf("cannot share %s: its path contains a colon", target)
		}
		mounts = append(mounts, real+":"+target+":ro")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "H=%s; C=\"$HOME/.claude\"\n", quote(dir))
	// Folders are missing or read-only in sandboxes created before this existed.
	b.WriteString(`for d in skills commands agents; do
  [ -d "$H/$d" ] || continue
  mkdir -p "$C/$d"
  [ -w "$C/$d" ] || continue
  for f in "$C/$d"/*; do if [ -L "$f" ] && [ ! -e "$f" ]; then rm -f "$f"; fi; done
  for f in "$H/$d"/*; do
    if [ -e "$f" ] && [ ! -e "$C/$d/${f##*/}" ]; then ln -s "$f" "$C/$d/${f##*/}"; fi
  done
done
if [ -d "$H/plugins" ] && [ ! -e "$C/plugins" ]; then ln -s "$H/plugins" "$C/plugins"; fi
`)
	if slices.Contains(parts, "settings") {
		s, err := claudeSettings(filepath.Join(dir, "settings.json"), slices.Contains(parts, "plugins"))
		if err != nil {
			return nil, "", err
		}
		if s != "" {
			fmt.Fprintf(&b, `t=$(mktemp "$C/settings.XXXXXX")
if jq --argjson s %s '. * $s' "$C/settings.json" >"$t"; then mv "$t" "$C/settings.json"; else rm -f "$t"; fi
`, quote(s))
		}
	}
	return mounts, b.String(), nil
}

// claudeSettings returns the shareable settings as JSON, or "" for none.
func claudeSettings(path string, plugins bool) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(data, &all); err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	out := map[string]json.RawMessage{}
	for _, k := range sharedSettings {
		if v, ok := all[k]; ok && (k != "enabledPlugins" || plugins) {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return "", nil
	}
	b, err := json.Marshal(out)
	return string(b), err
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
