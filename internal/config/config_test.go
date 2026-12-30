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
	if err != nil || len(c.Agents) != 6 || c.CPUs != 4 || !c.ShareGit {
		t.Fatalf("defaults: %+v, %v", c, err)
	}
	c, err = Load(write(t, "cpus = 2\n[agents.claude]\nmounts = [\"/tmp:/shared\"]\n[agents.lumo]\nnetwork = [\"x.example:443\"]\n[agents.mine]\nacp = [\"mine\", \"acp\"]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.CPUs != 2 || len(c.Agents["claude"].Kits) != 1 || len(c.Agents["claude"].Mounts) != 1 || c.Agents["mine"].Sandbox != "shell" {
		t.Errorf("bad merge: %+v", c)
	}
	if n := c.Agents["lumo"].Network; len(n) != 5 || n[4] != "x.example:443" {
		t.Errorf("network must be added to the built-in hosts: %v", n)
	}
	c, err = Load(write(t, "[agents.claude]\nkits = [\"extra\"]\n"))
	if k := c.Agents["claude"].Kits; err != nil || len(k) != 2 || k[1] != "extra" {
		t.Errorf("kits must be added to the built-in ones: %v, %v", k, err)
	}
	c, err = Load(write(t, "[agents.claude]\nsandbox = \"other\"\n"))
	if k := c.Agents["claude"].Kits; err != nil || len(k) != 0 {
		t.Errorf("another sandbox must not get the built-in kits: %v, %v", k, err)
	}
	c, err = Load(write(t, "[agents.lumo]\nlogin = [\"other\"]\n"))
	if err != nil || c.Agents["lumo"].Key != "" || c.Agents["mistral"].Key == "" {
		t.Errorf("a custom login must replace only that agent's built-in one: %v", err)
	}
	if c, err = Load(write(t, "share_git = false\n")); err != nil || c.ShareGit {
		t.Errorf("share_git = false was ignored: %v", err)
	}
	c, err = Load(write(t, "[agents.claude]\nmode = \"ask\"\n"))
	if err != nil || c.Agents["claude"].PermissionMode() != "default" {
		t.Errorf("mode: %+v, %v", c, err)
	}
	for conf, want := range map[string]string{
		"": "auto",
		"[agents.claude]\nmounts = [\"/tmp:/x\"]": "auto",
		"[agents.claude]\nmode = \"skip\"":        "bypassPermissions",
		"[agents.claude]\ncommand = [\"claude\"]": "",
		"[agents.claude]\nsandbox = \"shell\"":    "",
	} {
		if c, err = Load(write(t, conf)); err != nil || c.Agents["claude"].PermissionMode() != want {
			t.Errorf("%q: mode %q, want %q, %v", conf, c.Agents["claude"].PermissionMode(), want, err)
		}
	}
	for _, bad := range []string{"cpu = 2", "[agents.\"Bad Name\"]\nsandbox=\"x\"", "cpus = -1", "[",
		"[providers]\nnope = \"x\"", "[providers]\nopenai = \"\"", "[agents.kiro.providers]\nkiro = \"Bad Name\"",
		"[agents.claude]\nmode = \"yolo\"", "[agents.kiro]\nmode = \"auto\"", "[agents.claude]\nmode = \"auto\"\ncommand = [\"claude\"]"} {
		if _, err := Load(write(t, bad)); err == nil {
			t.Errorf("%q: want error", bad)
		}
	}
}

func TestSecretsFor(t *testing.T) {
	c, err := Load(write(t, "[secrets]\ngithub = \"gh auth token\"\n[agents.kiro.secrets]\ngithub = \"\"\n[agents.claude.secrets]\nopenai = \"key\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	for agent, want := range map[string]int{"claude": 2, "kiro": 0, "lumo": 1} {
		if got := c.SecretsFor(c.Agents[agent]); len(got) != want {
			t.Errorf("%s: got %v, want %d", agent, got, want)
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
