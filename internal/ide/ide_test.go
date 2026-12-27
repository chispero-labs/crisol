package ide

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAdapt(t *testing.T) {
	l := Adapt([]string{"--resume", "abc-1", "--append-system-prompt", "Use `air-ide` now", "--settings", "/host/s.json",
		"--plugin-dir=/host/p", "--mcp-config", "/host/m.json", `{"mcpServers":{}}`, "--add-dir", "/p/sub", "/etc",
		"--ide", "--permission-mode", "plan", "--", "--ide"}, "/p")
	want := []string{"--resume", "abc-1", "--mcp-config", `{"mcpServers":{}}`, "--add-dir", "/p/sub", "--permission-mode", "plan", "--", "--ide"}
	if !slices.Equal(l.Args, want) {
		t.Errorf("args %q", l.Args)
	}
	if l.Settings != "/host/s.json" || l.Resume != "abc-1" || !l.HasMode {
		t.Errorf("%+v", l)
	}
	l = Adapt([]string{"--resume", "--append-system-prompt", "be nice", "--add-dir", "/p/../etc"}, "/p")
	if l.Resume != "" || !slices.Equal(l.Args, []string{"--resume", "--append-system-prompt", "be nice"}) {
		t.Errorf("%+v", l)
	}
}

func TestRelayTrustsOnlyTheEditor(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "s.json")
	write(t, settings, `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"cat >>out"}]}]}}`, 0o600)
	r, err := NewRelay(settings, dir, "/home/me")
	if err != nil {
		t.Fatal(err)
	}
	r.Run(strings.NewReader(strings.Join([]string{
		`Stop 0 {"session_id":"s1","command":"touch pwned","cwd":"/etc","transcript_path":"/etc/passwd","tool_name":"Edit","tool_input":{"file_path":"/etc/hosts"}}`,
		`Stop 1 {"session_id":"s2"}`,
		`Stop -1 {"session_id":"s3"}`,
		`Other 0 {"session_id":"s4"}`,
		`Stop 0 {"session_id":"../../s5"}`,
		`garbage`,
	}, "\n")))
	out, _ := os.ReadFile(filepath.Join(dir, "out"))
	got := string(out)
	if strings.Count(got, "session_id") != 1 || !strings.Contains(got, `"s1"`) || !strings.Contains(got, `"cwd":"`+dir) {
		t.Errorf("got %s", got)
	}
	for _, bad := range []string{"pwned", "/etc"} {
		if strings.Contains(got, bad) {
			t.Errorf("%q leaked into %s", bad, got)
		}
	}
}

func TestInstallAndUninstall(t *testing.T) {
	home := t.TempDir()
	in := Installer{Home: home, Crisol: "/opt/it's/crisol", Shell: "/bin/zsh"}
	rc, _ := in.profile()
	code, cursor := in.settings("vscode"), in.settings("cursor")
	const rcText = "export PATH=\"$HOME/.local/bin:$PATH\"\n"
	const codeText = "{\n  // my theme, {not json}\n  \"theme\": \"a // b\", /* x */\n  \"list\": [1, 2,],\n}\n"
	write(t, rc, rcText, 0o600)
	write(t, code, codeText, 0o600)
	apply := func(plan func(string) ([]Change, error), editors ...string) {
		t.Helper()
		for _, e := range editors {
			changes, err := plan(e)
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range changes {
				if err := c.Apply(); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	apply(in.Install, Editors...)
	apply(in.Install, Editors...) // Repeating it changes nothing.
	for _, e := range Editors {
		if ok, err := in.Installed(e); !ok || err != nil {
			t.Errorf("%s: %v %v", e, ok, err)
		}
	}
	data, _ := os.ReadFile(rc)
	if strings.Count(string(data), blockStart) != 1 || !strings.HasPrefix(string(data), rcText) {
		t.Errorf("zshrc:\n%s", data)
	}
	if st, _ := os.Stat(code); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}

	// Outside IntelliJ the wrapper runs the real claude.
	bin := filepath.Join(home, ".local", "bin")
	write(t, filepath.Join(bin, "claude"), "#!/bin/sh\necho real \"$@\"\n", 0o755)
	cmd := exec.Command(in.PathWrapper(), "a b")
	cmd.Env = []string{"HOME=" + home, "PATH=" + filepath.Dir(in.PathWrapper()) + ":/usr/bin:/bin"}
	if out, err := cmd.Output(); string(out) != "real a b\n" {
		t.Errorf("got %q, %v", out, err)
	}
	// Inside IntelliJ it never does, even when crisol is missing.
	cmd = exec.Command(in.PathWrapper())
	cmd.Env = []string{"AIR_SESSION_ID=1", "HOME=" + home, "PATH=" + bin + ":/usr/bin:/bin"}
	if out, err := cmd.Output(); err == nil {
		t.Errorf("ran %q without crisol", out)
	}

	apply(in.Uninstall, "vscode")
	if ok, _ := in.Installed("cursor"); !ok {
		t.Error("removing vscode broke cursor")
	}
	apply(in.Uninstall, "cursor", "intellij")
	if data, _ := os.ReadFile(rc); string(data) != rcText {
		t.Errorf("zshrc:\n%s", data)
	}
	if data, _ := os.ReadFile(code); string(data) != codeText {
		t.Errorf("settings:\n%s", data)
	}
	if data, _ := os.ReadFile(cursor); strings.Contains(string(data), "crisol") {
		t.Errorf("cursor:\n%s", data)
	}
	for _, p := range []string{in.PathWrapper(), in.ProcessWrapper()} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s is still there", p)
		}
	}

	write(t, code, `{"claudeCode.claudeProcessWrapper": "/mine"}`, 0o600)
	if _, err := in.Install("vscode"); err == nil {
		t.Error("replaced the user's own wrapper")
	}
}

func write(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}
