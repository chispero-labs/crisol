package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestShareGit(t *testing.T) {
	host, box, project := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", host)
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(name string, args ...string) string {
		t.Helper()
		out, err := exec.Command(name, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s %q: %v\n%s", name, args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write(host+"/.gitconfig", "[user]\nname = Home O'Name\nemail = home@example.com\n[pull]\nrebase = true\n"+
		"[credential]\nhelper = secret-helper\n[http]\nextraHeader = secret-header\n"+
		"[includeIf \"hasconfig:remote.*.url:git@github.com:*/**\"]\npath = work\n")
	write(host+"/work", "[user]\nemail = work@example.com\n")
	write(host+"/.config/git/ignore", "*.local\n")
	write(host+"/private", "private-key\n")
	run("git", "init", "-q", project)
	run("git", "-C", project, "remote", "add", "origin", "git@github.com:me/app.git")
	run("git", "-C", project, "config", "core.excludesFile", host+"/private")

	script := shareGit(project)
	if strings.Contains(script, "secret") || strings.Contains(script, "private-key") {
		t.Fatalf("the script leaks host settings:\n%s", script)
	}
	t.Setenv("HOME", box)
	write(box+"/ignore", "mine\n")
	write(box+"/.gitconfig", "[core]\nexcludesFile = "+box+"/ignore\n")
	for range 2 { // It runs at every start.
		run("sh", "-c", script+githubOverHTTPS)
	}
	for key, want := range map[string]string{
		"user.name": "Home O'Name", "user.email": "work@example.com", "pull.rebase": "true",
		"url.https://github.com/.insteadOf": "git@github.com:\nssh://git@github.com/",
	} {
		if got := run("git", "config", "--global", "--get-all", key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	ignore, _ := os.ReadFile(box + "/ignore")
	if want := "mine\n# >>> crisol\n*.local\n# <<< crisol\n"; string(ignore) != want {
		t.Errorf("ignore file: %q, want %q", ignore, want)
	}
}
