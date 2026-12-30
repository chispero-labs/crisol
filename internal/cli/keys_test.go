package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chispero-labs/crisol/internal/config"
)

func TestPick(t *testing.T) {
	s := keyStore{
		"mistral": {"work": "pw", "personal": "pp"},
		"openai":  {"only": "po"},
		"groq":    {"default": "pd", "other": "px"},
	}
	for _, c := range []struct {
		provider, choice, want string
		fails                  bool
	}{
		{"mistral", "work", "pw", false},
		{"mistral", "subscription", "", false},
		{"mistral", "", "", true},
		{"mistral", "missing", "", true},
		{"openai", "", "po", false},
		{"groq", "", "pd", false},
		{"xai", "", "", false},
		{"xai", "work", "", true},
	} {
		got, err := s.pick(c.provider, c.choice)
		if got != c.want || (err != nil) != c.fails {
			t.Errorf("%+v: got %q, %v", c, got, err)
		}
	}
}

func TestPickSuggestsAValidChoice(t *testing.T) {
	_, err := keyStore{"mistral": {"work": "pw", "personal": "pp"}}.pick("mistral", "")
	if err == nil || !strings.HasSuffix(err.Error(), "[providers]\nmistral = \"personal\"") {
		t.Errorf("got %v", err)
	}
}

func testApp(t *testing.T, conf string) *app {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return &app{cfg: cfg, confDir: dir}
}

func TestUseKeys(t *testing.T) {
	a := testApp(t, "[providers]\nmistral = \"work\"\n[agents.opencode.providers]\nmistral = \"personal\"\n[agents.mine]\ncommand = [\"mine\"]\n[agents.mine.providers]\ngroq = \"g\"\n")
	if err := a.saveKeys(keyStore{
		"mistral": {"work": "pw", "personal": "pp"}, "openai": {"x": "po"}, "groq": {"g": "pg"},
	}); err != nil {
		t.Fatal(err)
	}
	for agent, want := range map[string]string{
		"mistral":  "MISTRAL_API_KEY=pw VIBE_AUTH_MECHANISM=api_key",
		"opencode": "GROQ_API_KEY=pg MISTRAL_API_KEY=pp VIBE_AUTH_MECHANISM=api_key OPENAI_API_KEY=po",
		"mine":     "GROQ_API_KEY=pg",
		"claude":   "",
	} {
		tg := &target{agent: a.cfg.Agents[agent]}
		if err := a.useKeys(tg); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(tg.env, " "); got != want {
			t.Errorf("%s: got %q, want %q", agent, got, want)
		}
		if agent == "mine" && !slices.Contains(tg.agent.Network, "api.groq.com:443") {
			t.Errorf("the provider's hosts must be allowed: %v", tg.agent.Network)
		}
	}
}

// fakeSBX logs its arguments, and fails when FAIL is set.
func fakeSBX(t *testing.T) (calls func() string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "sbx"), []byte("#!/bin/sh\necho \"$*\" >> \"$FAKE/log\"\n[ -z \"$FAIL\" ]\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("FAKE", dir)
	return func() string {
		b, _ := os.ReadFile(filepath.Join(dir, "log"))
		return string(b)
	}
}

func TestAddAndRemoveKey(t *testing.T) {
	calls := fakeSBX(t)
	a := testApp(t, "")
	t.Setenv("FAIL", "1")
	if err := a.key([]string{"add", "groq", "work"}); err == nil {
		t.Error("want sbx's failure")
	}
	if s, _ := a.loadKeys(); len(s) != 0 {
		t.Errorf("recorded a key that sbx did not store: %v", s)
	}
	t.Setenv("FAIL", "")
	for range 2 { // the second time replaces the value and keeps the placeholder
		if err := a.key([]string{"add", "groq", "work"}); err != nil {
			t.Fatal(err)
		}
	}
	s, err := a.loadKeys()
	if err != nil {
		t.Fatal(err)
	}
	p := s["groq"]["work"]
	add := "secret set-custom --placeholder " + p + " --host api.groq.com\n"
	if !strings.HasPrefix(p, "crisol-groq-work-") || strings.Count(calls(), add) != 2 {
		t.Errorf("placeholder %q, calls:\n%s", p, calls())
	}
	if err := a.key([]string{"rm", "groq", "work"}); err != nil {
		t.Fatal(err)
	}
	if s, _ := a.loadKeys(); len(s) != 0 || !strings.Contains(calls(), "secret rm --placeholder "+p+" --force\n") {
		t.Errorf("not removed: %v\n%s", s, calls())
	}
	for _, bad := range [][]string{{}, {"add"}, {"add", "nope"}, {"add", "groq", "subscription"}, {"add", "groq", "A b"}, {"rm", "groq"}} {
		if err := a.key(bad); err == nil {
			t.Errorf("%v: want an error", bad)
		}
	}
}
