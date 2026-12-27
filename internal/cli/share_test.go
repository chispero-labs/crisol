package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestShareClaudeLeavesPrivatePartsOut(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, d := range []string{"skills", "plugins", "projects"} {
		if err := os.MkdirAll(filepath.Join(home, ".claude", d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	settings := `{"model":"it's","env":{"TOKEN":"secret"},"hooks":{},"enabledPlugins":{"p":true}}`
	if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	mounts, script, err := shareClaude([]string{"skills", "agents", "settings"})
	if err != nil {
		t.Fatal(err)
	}
	if len(mounts) != 1 || !strings.HasSuffix(mounts[0], "/.claude/skills:ro") {
		t.Errorf("mounts %q", mounts)
	}
	if !strings.Contains(script, `{"model":"it'\''s"}`) || strings.Contains(script, "secret") || strings.Contains(script, "enabledPlugins") {
		t.Errorf("script:\n%s", script)
	}
}
