package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chispero-labs/crisol/internal/config"
)

func TestModeScript(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("no jq")
	}
	for _, original := range []string{`{"model":"x","permissions":{"allow":["a"],"defaultMode":"bypassPermissions"}}`, `{"model":"x"}`, ""} {
		home := t.TempDir()
		file := filepath.Join(home, ".claude", "settings.json")
		if original != "" {
			if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(original), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		query := func(q string) string {
			out, err := exec.Command("jq", "-c", q, file).Output()
			if err != nil {
				t.Fatal(err)
			}
			return strings.TrimSpace(string(out))
		}
		run := func(mode string) {
			cmd := exec.Command("sh", "-euc", modeScript(mode))
			cmd.Env = append(os.Environ(), "HOME="+home)
			if out, err := cmd.CombinedOutput(); err != nil || len(out) > 0 {
				t.Fatalf("%q: %v %s", mode, err, out)
			}
		}
		run("")
		if _, err := os.Stat(file); (err == nil) != (original != "") {
			t.Errorf("no mode must change nothing: %v", err)
		}
		for _, m := range []string{"auto", "default"} {
			run(m)
			if got := query(".permissions.defaultMode"); got != `"`+m+`"` {
				t.Errorf("%q: got %s, want %s", original, got, m)
			}
		}
		run("")
		want := "null"
		if strings.Contains(original, "bypass") {
			want = `"bypassPermissions"`
			if query(".permissions.allow") != `["a"]` {
				t.Error("other permissions were lost")
			}
		}
		if got := query(".permissions.defaultMode"); got != want {
			t.Errorf("%q: restored %s, want %s", original, got, want)
		}
		if original != "" && query(".model") != `"x"` {
			t.Error("other settings were lost")
		}
		if left, _ := filepath.Glob(filepath.Join(home, ".claude", "*")); len(left) != 1 {
			t.Errorf("left behind: %v", left)
		}
	}
}

func TestTerminalCommand(t *testing.T) {
	for mode, want := range map[string]string{
		"": "", "skip": "", "auto": "claude --permission-mode auto", "ask": "claude --permission-mode default",
	} {
		if got := strings.Join(terminalCommand(config.Agent{Mode: mode}), " "); got != want {
			t.Errorf("%q: got %q, want %q", mode, got, want)
		}
	}
	if got := terminalCommand(config.Agent{Command: []string{"vibe"}}); len(got) != 1 {
		t.Errorf("got %v", got)
	}
}
