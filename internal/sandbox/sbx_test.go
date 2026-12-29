package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeSBX puts a stand-in sbx on the PATH. It logs its arguments and refuses
// folders until "policy refresh" has run, or always when stuck.
func fakeSBX(t *testing.T, stuck bool) (calls func() string) {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
shift
echo "$*" >> "$FAKE/log"
case "$1 $2" in
"policy refresh") touch "$FAKE/fresh" ;;
"secret ls") echo '{"secrets":[{"scope":"global","name":"anthropic"},{"scope":"box1","name":"github"}]}' ;;
"exec broken") echo "some other failure" >&2; exit 3 ;;
exec*) if [ -n "$STUCK" ] || [ ! -e "$FAKE/fresh" ]; then
  echo "error: mount policy denied: /x: fs:mount:read denied" >&2; exit 125; fi ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "sbx"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("FAKE", dir)
	t.Setenv("STUCK", map[bool]string{true: "1"}[stuck])
	return func() string {
		b, _ := os.ReadFile(filepath.Join(dir, "log"))
		return string(b)
	}
}

func TestStaleSessionIsRepaired(t *testing.T) {
	calls := fakeSBX(t, false)
	if err := (SBX{}).Script("box", "true"); err != nil {
		t.Fatal(err)
	}
	if want := "exec box sh -c true\npolicy refresh\nexec box sh -c true\n"; calls() != want {
		t.Errorf("calls:\n%s", calls())
	}
}

func TestPersistentDenialSuggestsLogin(t *testing.T) {
	calls := fakeSBX(t, true)
	err := (SBX{}).Script("box", "true")
	if err == nil || !strings.Contains(err.Error(), "sbx login") {
		t.Errorf("got %v", err)
	}
	if n := strings.Count(calls(), "exec"); n != 2 {
		t.Errorf("tried %d times, want 2", n)
	}
}

func TestOtherFailuresAreNotRetried(t *testing.T) {
	calls := fakeSBX(t, false)
	if err := (SBX{}).Script("broken", "x"); err == nil {
		t.Error("want an error")
	}
	if strings.Contains(calls(), "refresh") {
		t.Error("refreshed after an unrelated failure")
	}
}

func TestHasSecret(t *testing.T) {
	fakeSBX(t, false)
	for _, c := range []struct {
		service, box string
		want         bool
	}{
		{"anthropic", "", true}, {"anthropic", "box2", true},
		{"github", "box1", true}, {"github", "box2", false}, {"github", "", false},
	} {
		if got, err := (SBX{}).HasSecret(c.service, c.box); err != nil || got != c.want {
			t.Errorf("%+v: got %v, %v", c, got, err)
		}
	}
}

func TestShare(t *testing.T) {
	calls := fakeSBX(t, false)
	if err := (SBX{}).ShareSecret("copilot", "gh auth token"); err != nil {
		t.Fatal(err)
	}
	if want := "secret set copilot --force --refresh on-demand --command gh auth token\n"; calls() != want {
		t.Errorf("got %q, want %q", calls(), want)
	}
}

func TestCommandArgs(t *testing.T) {
	for want, cmd := range map[string]*exec.Cmd{
		"sbx secret set-custom --placeholder p --host a --host b": SBX{}.StoreKey("p", []string{"a", "b"}),
		"sbx run --name box -e K=v -- --continue":                 SBX{}.Attach("box", []string{"--continue"}, "K=v"),
		"sbx run --name box":                                      SBX{}.Attach("box", nil),
		"sbx exec -i -t -w /p -e K=v box vibe":                    SBX{}.Terminal("box", "/p", []string{"vibe"}, "K=v"),
	} {
		if got := strings.Join(cmd.Args, " "); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
}

func TestCreateArgs(t *testing.T) {
	got := strings.Join(createArgs(Spec{Name: "n", Agent: "claude", Project: "/p", Memory: "8g", CPUs: 4,
		Mounts: []string{"/a:/a:ro"}, Kits: []string{"k1", "k2"}}), " ")
	if want := "create --name n --cpus 4 --memory 8g --kit k1 --kit k2 claude /p /a:/a:ro"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
