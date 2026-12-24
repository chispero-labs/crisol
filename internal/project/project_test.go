package project

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestResolveGuards(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	conf := filepath.Join(home, ".config", "crisol")
	proj := filepath.Join(home, "code", "app")
	for _, d := range []string{conf, proj} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	link := filepath.Join(root, "link")
	if err := os.Symlink(home, link); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"/", root, home, link, conf, filepath.Dir(conf), filepath.Join(root, "missing")} {
		if got, err := Resolve(bad, conf); err == nil {
			t.Errorf("Resolve(%s) = %s, want error", bad, got)
		}
	}
	if got, err := Resolve(filepath.Dir(conf), filepath.Join(home, ".config", "absent")); err == nil {
		t.Errorf("parent of a missing protected folder allowed: %s", got)
	}
	want, _ := filepath.EvalSymlinks(proj)
	if got, err := Resolve(filepath.Join(link, "code", "app"), conf); err != nil || got != want {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
}

func TestSandboxName(t *testing.T) {
	valid := regexp.MustCompile(`^[a-z0-9][a-z0-9-]*[a-z0-9]$`)
	for _, p := range []string{"/a/My App", "/a/ñ", "/a/" + strings.Repeat("long-", 40)} {
		n := SandboxName("abcdefghijklmnopqrst", p)
		if !valid.MatchString(n) || len(n) > 63 {
			t.Errorf("bad name %q", n)
		}
	}
	if SandboxName("claude", "/a/app") == SandboxName("claude", "/b/app") {
		t.Error("same-named folders must get different sandboxes")
	}
}
