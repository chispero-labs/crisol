package ide

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// Installer changes the user's editors and shell so that they start Claude
// through crisol, and undoes it.
type Installer struct {
	Home   string // the user's home folder
	Crisol string // a path to crisol that stays valid after updates
	Shell  string // the login shell, such as /bin/zsh
}

// Editors are the supported editors.
var Editors = []string{"intellij", "vscode", "cursor"}

// Change is one file to write. A nil Data removes the file.
type Change struct {
	Path    string
	Data    []byte
	Mode    fs.FileMode
	Summary string
}

const (
	wrapperKey = "claudeCode.claudeProcessWrapper"
	blockStart = "# >>> crisol ide >>>"
	blockEnd   = "# <<< crisol ide <<<"
)

func (in Installer) data() string { return filepath.Join(in.Home, ".local", "share", "crisol") }

// PathWrapper is the claude command that IntelliJ finds on PATH.
func (in Installer) PathWrapper() string { return filepath.Join(in.data(), "bin", "claude") }

// ProcessWrapper is the program that VS Code and Cursor start.
func (in Installer) ProcessWrapper() string {
	return filepath.Join(in.data(), "libexec", "claude-wrapper")
}

func (in Installer) settings(editor string) string {
	name := map[string]string{"vscode": "Code", "cursor": "Cursor"}[editor]
	base := filepath.Join(in.Home, ".config")
	if runtime.GOOS == "darwin" {
		base = filepath.Join(in.Home, "Library", "Application Support")
	}
	return filepath.Join(base, name, "User", "settings.json")
}

func (in Installer) profile() (string, error) {
	switch filepath.Base(in.Shell) {
	case "zsh":
		return filepath.Join(in.Home, ".zshrc"), nil
	case "bash":
		if runtime.GOOS == "darwin" {
			return filepath.Join(in.Home, ".bash_profile"), nil
		}
		return filepath.Join(in.Home, ".bashrc"), nil
	}
	return "", fmt.Errorf("cannot set up the shell %q; use zsh or bash, or put %s first on PATH yourself",
		in.Shell, filepath.Dir(in.PathWrapper()))
}

// Detected reports whether the editor seems to be installed.
func (in Installer) Detected(editor string) bool {
	paths := map[string][]string{
		"intellij": {"/Applications/IntelliJ IDEA*.app", in.Home + "/Applications/IntelliJ IDEA*.app",
			in.Home + "/Library/Application Support/JetBrains/IntelliJIdea*", in.Home + "/.config/JetBrains/IntelliJIdea*"},
		"vscode": {"/Applications/Visual Studio Code.app", in.Home + "/Applications/Visual Studio Code.app", filepath.Dir(in.settings("vscode"))},
		"cursor": {"/Applications/Cursor.app", in.Home + "/Applications/Cursor.app", filepath.Dir(in.settings("cursor"))},
	}
	for _, p := range paths[editor] {
		if m, _ := filepath.Glob(p); len(m) > 0 {
			return true
		}
	}
	return false
}

// Installed reports whether the editor is set up to use crisol.
func (in Installer) Installed(editor string) (bool, error) {
	if editor == "intellij" {
		p, err := in.profile()
		if err != nil {
			return false, nil
		}
		data, err := read(p)
		_, statErr := os.Stat(in.PathWrapper())
		return bytes.Contains(data, []byte(blockStart)) && statErr == nil, err
	}
	data, err := read(in.settings(editor))
	if err != nil {
		return false, err
	}
	v, _, err := wrapperSetting(data)
	_, statErr := os.Stat(in.ProcessWrapper())
	return v == in.ProcessWrapper() && statErr == nil, err
}

// Install plans the changes that connect an editor.
func (in Installer) Install(editor string) ([]Change, error) {
	if editor == "intellij" {
		p, err := in.profile()
		if err != nil {
			return nil, err
		}
		data, err := read(p)
		if err != nil {
			return nil, err
		}
		line := "export PATH=" + shellQuote(filepath.Dir(in.PathWrapper())) + `:"$PATH"`
		data = removeBlock(data)
		if len(data) > 0 && !bytes.HasSuffix(data, []byte("\n")) {
			data = append(data, '\n')
		}
		// Last, so that it comes before the folders added earlier in the file.
		data = append(data, blockStart+"\n"+line+"\n"+blockEnd+"\n"...)
		return []Change{
			{in.PathWrapper(), []byte(in.pathScript()), 0o755, "create the claude wrapper"},
			{p, data, 0o644, "add: " + line},
		}, nil
	}
	path := in.settings(editor)
	data, err := read(path)
	if err != nil {
		return nil, err
	}
	changes := []Change{{in.ProcessWrapper(), []byte(in.processScript()), 0o755, "create the claude wrapper"}}
	v, found, err := wrapperSetting(data)
	switch {
	case err != nil:
		return nil, fmt.Errorf("%s: %w", path, err)
	case v == in.ProcessWrapper():
		return changes, nil
	case found:
		return nil, fmt.Errorf("%s already sets %s; remove it first", path, wrapperKey)
	}
	value, _ := json.Marshal(in.ProcessWrapper())
	line := fmt.Sprintf("%q: %s", wrapperKey, value)
	if data, err = addSetting(data, line); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return append(changes, Change{path, data, 0o644, "add: " + line}), nil
}

// Uninstall plans the changes that disconnect an editor. The wrapper shared by
// VS Code and Cursor stays while the other one uses it.
func (in Installer) Uninstall(editor string) ([]Change, error) {
	var changes []Change
	remove := func(p string) {
		if _, err := os.Lstat(p); err == nil {
			changes = append(changes, Change{Path: p, Summary: "delete the claude wrapper"})
		}
	}
	if editor == "intellij" {
		if p, err := in.profile(); err == nil {
			data, err := read(p)
			if err != nil {
				return nil, err
			}
			if clean := removeBlock(data); !bytes.Equal(clean, data) {
				changes = append(changes, Change{p, clean, 0o644, "remove crisol's PATH line"})
			}
		}
		remove(in.PathWrapper())
		return changes, nil
	}
	path := in.settings(editor)
	data, err := read(path)
	if err != nil {
		return nil, err
	}
	v, _, err := wrapperSetting(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if v == in.ProcessWrapper() {
		clean := settingLine.ReplaceAll(data, nil)
		if _, found, err := wrapperSetting(clean); err != nil || found {
			return nil, fmt.Errorf("could not edit %s; remove %s from it yourself", path, wrapperKey)
		}
		changes = append(changes, Change{path, clean, 0o644, "remove " + wrapperKey})
	}
	other := map[string]string{"vscode": "cursor", "cursor": "vscode"}[editor]
	if used, err := in.Installed(other); err != nil {
		return nil, err
	} else if !used {
		remove(in.ProcessWrapper())
	}
	return changes, nil
}

// Apply makes the change, replacing files atomically.
func (c Change) Apply() error {
	if c.Data == nil {
		return os.Remove(c.Path)
	}
	path, mode := c.Path, c.Mode
	// Dotfiles are often links into another folder; keep the link.
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
		if st, err := os.Stat(path); err == nil && c.Mode&0o111 == 0 {
			mode = st.Mode().Perm()
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".crisol-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(c.Data)
	if err = errors.Join(err, tmp.Chmod(mode), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// pathScript runs crisol for IntelliJ's agent sessions and the real claude for
// everything else, even if crisol itself is gone.
func (in Installer) pathScript() string {
	return `#!/bin/sh
# Installed by "crisol ide install". Remove with "crisol ide uninstall".
if [ -n "$AIR_SESSION_ID" ]; then
  exec ` + shellQuote(in.Crisol) + ` ide run intellij "$@"
fi
self=` + shellQuote(filepath.Dir(in.PathWrapper())) + `
IFS=:
for d in $PATH "$HOME/.local/bin"; do
  if [ "$d" != "$self" ] && [ -f "$d/claude" ] && [ -x "$d/claude" ]; then exec "$d/claude" "$@"; fi
done
echo "claude: command not found" >&2
exit 127
`
}

func (in Installer) processScript() string {
	return `#!/bin/sh
# Installed by "crisol ide install". Remove with "crisol ide uninstall".
exec ` + shellQuote(in.Crisol) + ` ide run vscode "$@"
`
}

func read(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return data, err
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

var (
	block       = regexp.MustCompile(`(?s)` + regexp.QuoteMeta(blockStart) + `.*?` + regexp.QuoteMeta(blockEnd) + `\n?`)
	settingLine = regexp.MustCompile(`[ \t]*"` + regexp.QuoteMeta(wrapperKey) + `"\s*:\s*"(?:[^"\\]|\\.)*"[ \t]*,?[ \t]*\r?\n?`)
)

func removeBlock(data []byte) []byte { return block.ReplaceAll(data, nil) }

func wrapperSetting(data []byte) (value string, found bool, err error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return "", false, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(plainJSON(data), &m); err != nil {
		return "", false, err
	}
	raw, ok := m[wrapperKey]
	if !ok || string(raw) == "null" {
		return "", ok, nil
	}
	return value, true, json.Unmarshal(raw, &value)
}

// addSetting inserts a line at the top, keeping comments and formatting.
func addSetting(data []byte, line string) ([]byte, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return []byte("{\n  " + line + "\n}\n"), nil
	}
	plain := plainJSON(data)
	var m map[string]json.RawMessage
	if err := json.Unmarshal(plain, &m); err != nil {
		return nil, err
	}
	i := bytes.IndexByte(plain, '{') + 1
	if len(m) > 0 {
		line += ","
	}
	out := append([]byte{}, data[:i]...)
	out = append(out, "\n  "+line...)
	if !bytes.HasPrefix(bytes.TrimLeft(data[i:], " \t\r"), []byte("\n")) {
		out = append(out, '\n')
	}
	return append(out, data[i:]...), nil
}

// plainJSON blanks out the comments and trailing commas that editors allow,
// without moving anything else.
func plainJSON(data []byte) []byte {
	out := bytes.Clone(data)
	comma := -1
	for i := 0; i < len(out); i++ {
		switch c := out[i]; {
		case c == '"':
			comma = -1
			for i++; i < len(out) && out[i] != '"'; i++ {
				if out[i] == '\\' {
					i++
				}
			}
		case c == '/' && i+1 < len(out) && out[i+1] == '/':
			for ; i < len(out) && out[i] != '\n'; i++ {
				out[i] = ' '
			}
		case c == '/' && i+1 < len(out) && out[i+1] == '*':
			end := bytes.Index(out[i+2:], []byte("*/"))
			stop := len(out)
			if end >= 0 {
				stop = i + 2 + end + 2
			}
			for ; i < stop; i++ {
				if out[i] != '\n' {
					out[i] = ' '
				}
			}
			i--
		case c == ',':
			comma = i
		case c == '}' || c == ']':
			if comma >= 0 {
				out[comma] = ' '
			}
			comma = -1
		case c != ' ' && c != '\t' && c != '\r' && c != '\n':
			comma = -1
		}
	}
	return out
}
