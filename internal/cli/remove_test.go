package cli

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chispero-labs/crisol/internal/config"
	"github.com/chispero-labs/crisol/internal/project"
	"github.com/chispero-labs/crisol/internal/sandbox"
)

func TestRemove(t *testing.T) {
	dir, folder := t.TempDir(), t.TempDir()
	path, err := project.Canonical(folder)
	if err != nil {
		t.Fatal(err)
	}
	mistral := project.SandboxName("mistral", path)
	boxes, err := json.Marshal([]sandbox.Info{
		{Name: mistral, Agent: "shell", Status: "stopped", Workspaces: []string{path}},
		{Name: "crisol-claude-x-1", Agent: "claude", Status: "running"},
		{Name: "crisol-kiro-y-2", Agent: "kiro", Status: "stopped"},
		{Name: "someone-elses", Agent: "claude", Status: "stopped"},
	})
	if err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nshift\nif [ \"$1\" = ls ]; then cat \"$FAKE/boxes\"; else echo \"$*\" >> \"$FAKE/log\"; fi\n"
	for name, body := range map[string][]byte{"sbx": []byte(script), "boxes": boxes} {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("FAKE", dir)
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := &app{cfg: cfg, confDir: filepath.Join(dir, "conf")}
	for _, c := range []struct {
		args, answer, want string
		fails              bool
	}{
		{args: "mistral " + path, answer: "y\n", want: mistral},
		{args: "mistral " + path, answer: "n\n", fails: true},
		{args: "mistral " + path, answer: "", fails: true},
		{args: "crisol-claude-x-1 crisol-kiro-y-2 --yes", want: "crisol-claude-x-1 crisol-kiro-y-2"},
		{args: "--stopped --yes", want: mistral + " crisol-kiro-y-2"},
		{args: "someone-elses --yes", fails: true},
		{args: "crisol-claude-x-1 someone-elses --yes", fails: true},
		{args: "opencode " + path + " --yes", fails: true},
		{args: "--stopped mistral --yes", fails: true},
		{args: "--all --yes", fails: true},
		{args: "", fails: true},
	} {
		log := filepath.Join(dir, "log")
		if err := os.WriteFile(log, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		err := a.remove(strings.Fields(c.args), strings.NewReader(c.answer), io.Discard)
		got, _ := os.ReadFile(log)
		want := ""
		if c.want != "" {
			want = "rm --force " + c.want + "\n"
		}
		if string(got) != want || (err != nil) != c.fails {
			t.Errorf("rm %s (answer %q): ran %q, want %q; error %v", c.args, c.answer, got, want, err)
		}
	}
	var out strings.Builder
	a.table(&out, []sandbox.Info{{Name: mistral, Agent: "shell", Workspaces: []string{path}}})
	if !strings.Contains(out.String(), "\nmistral ") {
		t.Errorf("the table must name the agent, not its kit:\n%s", out.String())
	}
}
