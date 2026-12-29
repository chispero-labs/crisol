package cli

import (
	"io"
	"strings"
	"testing"

	"github.com/chispero-labs/crisol/internal/config"
)

func TestAskScope(t *testing.T) {
	cfg, err := config.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, agent := range []string{"copilot", "kiro", "lumo", "mistral"} {
		for in, want := range map[string]bool{"1\n": true, " 2 \n": false} {
			if got, err := askScope(cfg.Agents[agent], strings.NewReader(in), io.Discard); err != nil || got != want {
				t.Errorf("%s %q: got %v, %v", agent, in, got, err)
			}
		}
		for _, in := range []string{"", "\n", "y\n"} {
			if _, err := askScope(cfg.Agents[agent], strings.NewReader(in), io.Discard); err == nil {
				t.Errorf("%s %q: want an error", agent, in)
			}
		}
	}
}
