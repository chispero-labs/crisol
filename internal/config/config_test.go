package config

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, s string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestLoad(t *testing.T) {
	c, err := Load(t.TempDir())
	if err != nil || len(c.Agents) != 6 || c.CPUs != 4 {
		t.Fatalf("defaults: %+v, %v", c, err)
	}
	c, err = Load(write(t, "cpus = 2\n[agents.claude]\nmounts = [\"/tmp:/shared\"]\n[agents.lumo]\nnetwork = [\"x.example:443\"]\n[agents.mine]\nacp = [\"mine\", \"acp\"]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.CPUs != 2 || c.Agents["claude"].Install == "" || len(c.Agents["claude"].Mounts) != 1 || c.Agents["mine"].Sandbox != "shell" {
		t.Errorf("bad merge: %+v", c)
	}
	if n := c.Agents["lumo"].Network; len(n) != 4 || n[3] != "x.example:443" {
		t.Errorf("network must be added to the built-in hosts: %v", n)
	}
	for _, bad := range []string{"cpu = 2", "[agents.\"Bad Name\"]\nsandbox=\"x\"", "cpus = -1", "["} {
		if _, err := Load(write(t, bad)); err == nil {
			t.Errorf("%q: want error", bad)
		}
	}
}

func TestMountArg(t *testing.T) {
	d := t.TempDir()
	for in, want := range map[string]string{
		d + ":/x":    d + ":/x:ro",
		d + ":/x:ro": d + ":/x:ro",
		d + ":/x:rw": d + ":/x",
	} {
		if got, err := MountArg(in); err != nil || got != want {
			t.Errorf("MountArg(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{d, "rel:/x", d + ":x", d + ":/x:rx", d + "/missing:/x"} {
		if got, err := MountArg(bad); err == nil {
			t.Errorf("MountArg(%q) = %q, want error", bad, got)
		}
	}
}
