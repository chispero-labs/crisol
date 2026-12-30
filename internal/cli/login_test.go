package cli

import (
	"fmt"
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
		want := []scope{allProjects, thisProject}
		if agent == "mistral" {
			want = []scope{withBrowser, allProjects, thisProject}
		}
		for i, want := range want {
			in := fmt.Sprintf(" %d \n", i+1)
			if got, err := askScope(cfg.Agents[agent], strings.NewReader(in), io.Discard); err != nil || got != want {
				t.Errorf("%s %q: got %v, %v", agent, in, got, err)
			}
		}
		for _, in := range []string{"", "\n", "y\n", "0\n", "4\n"} {
			if _, err := askScope(cfg.Agents[agent], strings.NewReader(in), io.Discard); err == nil {
				t.Errorf("%s %q: want an error", agent, in)
			}
		}
	}
}
