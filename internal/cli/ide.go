package cli

import (
	"bufio"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/chispero-labs/crisol/internal/ide"
)

const ideUsage = `usage: crisol ide                             show the editors
       crisol ide install [editor...] [--yes]    use crisol in all editors found, or those named
       crisol ide uninstall [editor...] [--yes]  undo it
editors: intellij, vscode, cursor`

func (a *app) ide(args []string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if len(args) >= 2 && args[0] == "run" {
		return a.ideRun(args[1], args[2:], home)
	}
	crisol, err := stablePath()
	if err != nil {
		return err
	}
	in := ide.Installer{Home: home, Crisol: crisol, Shell: os.Getenv("SHELL")}
	if len(args) == 0 {
		return ideStatus(in)
	}
	if args[0] != "install" && args[0] != "uninstall" {
		return errors.New(ideUsage)
	}
	install, yes := args[0] == "install", false
	var editors []string
	for _, e := range args[1:] {
		switch {
		case e == "--yes" || e == "-y":
			yes = true
		case slices.Contains(ide.Editors, e):
			editors = append(editors, e)
		default:
			return fmt.Errorf("unknown editor %q\n%s", e, ideUsage)
		}
	}
	if len(editors) == 0 {
		for _, e := range ide.Editors {
			if !install || in.Detected(e) {
				editors = append(editors, e)
			}
		}
		if len(editors) == 0 {
			return errors.New("no supported editor found; name one to set it up anyway: intellij, vscode, cursor")
		}
	}
	return ideApply(in, install, yes, editors, os.Stdin, os.Stdout)
}

func ideStatus(in ide.Installer) error {
	for _, e := range ide.Editors {
		on, err := in.Installed(e)
		if err != nil {
			return err
		}
		state := "not found on this computer"
		if on {
			state = "uses crisol"
		} else if in.Detected(e) {
			state = "not set up; run: crisol ide install " + e
		}
		fmt.Printf("%-10s %s\n", e, state)
	}
	return nil
}

func ideApply(in ide.Installer, install, yes bool, editors []string, r io.Reader, w io.Writer) error {
	plan := in.Uninstall
	if install {
		plan = in.Install
	}
	// Plan everything first, so that a problem leaves nothing half done.
	total := 0
	for _, e := range editors {
		changes, err := plan(e)
		if err != nil {
			return err
		}
		for _, c := range changes {
			fmt.Fprintf(w, "%s: %s\n    %s\n", e, c.Path, c.Summary)
		}
		total += len(changes)
	}
	if total == 0 {
		fmt.Fprintln(w, "Nothing to do.")
		return nil
	}
	if !yes {
		fmt.Fprint(w, "Make these changes? [y/N] ")
		answer, _ := bufio.NewReader(r).ReadString('\n')
		if s := strings.ToLower(strings.TrimSpace(answer)); s != "y" && s != "yes" {
			return errors.New("cancelled")
		}
	}
	for _, e := range editors {
		// Plan again: VS Code and Cursor share a wrapper.
		changes, err := plan(e)
		if err != nil {
			return err
		}
		for _, c := range changes {
			if err := c.Apply(); err != nil {
				return err
			}
		}
	}
	fmt.Fprintln(w, "Done. Quit and reopen the editors to use it.")
	if install {
		fmt.Fprintln(w, "The first start in a project is slow; prepare it with: crisol setup claude <folder>")
	}
	return nil
}

// stablePath returns crisol's own path, avoiding Homebrew's versioned folder,
// which disappears with the next update.
func stablePath() (string, error) {
	exe, err := os.Executable()
	if err != nil || !strings.Contains(exe, "/Caskroom/") {
		return exe, err
	}
	p, err := exec.LookPath("crisol")
	if err != nil {
		return "", err
	}
	return filepath.Abs(p)
}

// ideRun is what the installed wrappers call in place of claude.
func (a *app) ideRun(editor string, args []string, home string) error {
	if editor == "vscode" {
		// The first argument is the extension's own claude, for this computer.
		if len(args) > 0 && filepath.IsAbs(args[0]) {
			args = args[1:]
		}
	} else if editor != "intellij" {
		return errors.New(ideUsage)
	}
	t, err := a.target([]string{"claude"})
	if err != nil {
		return err
	}
	l := ide.Adapt(args, t.project)
	if hostSession(home, l.Resume) {
		if editor == "vscode" {
			return errors.New("this conversation was started outside crisol, so its history is not in the sandbox; start a new one")
		}
		return resumeOnHost(args, home)
	}
	if len(l.Dropped) > 0 {
		fmt.Fprintf(os.Stderr, "crisol: ignoring %s, which cannot work in the sandbox\n", strings.Join(l.Dropped, ", "))
	}
	t.agent.Install = "" // Only ACP needs it.
	if err := a.prepare(t); err != nil {
		return err
	}
	mode := t.agent.PermissionMode()
	if mode == "" && editor != "vscode" {
		mode = "default" // Sandboxes skip permission prompts unless told otherwise.
	}
	if mode != "" && !l.HasMode {
		l.Args = append([]string{"--permission-mode", mode}, l.Args...)
	}
	if editor == "vscode" {
		return a.ideStream(t, l)
	}
	if !isTerminal(os.Stdin) || !isTerminal(os.Stdout) {
		return a.ideStream(t, l) // A script, such as: claude -p
	}
	return a.ideTerminal(t, l, home)
}

func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// ideTerminal runs Claude's terminal UI and relays its status to the editor.
func (a *app) ideTerminal(t *target, l ide.Launch, home string) error {
	id := rand.Text()
	// The shell records its process id and then becomes claude.
	pidFile := "/tmp/crisol-pid-" + id
	argv := []string{"sh", "-c", `echo $$ >"$0"; exec "$@"`, pidFile, "claude"}
	if l.Settings != "" {
		file := "/tmp/crisol-events-" + id
		stop, settings, err := a.relay(t, l.Settings, file, home)
		if err != nil {
			fmt.Fprintln(os.Stderr, "crisol: the editor will not show this session's status:", err)
		} else {
			defer stop()
			argv = append(argv, "--settings", settings)
		}
	}
	signal.Ignore(os.Interrupt)
	closed := make(chan os.Signal, 1)
	signal.Notify(closed, syscall.SIGTERM, syscall.SIGHUP)
	cmd := a.sbx.Terminal(t.name, t.project, append(argv, l.Args...))
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-closed:
		// Closing the tab ends sbx, but not claude inside the sandbox.
		err := a.sbx.Kill(t.name, pidFile)
		_ = cmd.Process.Kill()
		return err
	}
}

func (a *app) relay(t *target, hostSettings, file, home string) (stop func(), settings string, err error) {
	r, err := ide.NewRelay(hostSettings, t.project, home)
	if err != nil {
		return nil, "", err
	}
	if settings, err = r.Settings(file); err != nil {
		return nil, "", err
	}
	// Ends when its stdin closes, so nothing stays behind in the sandbox.
	script := `: >"$0"; tail -n +1 -f "$0" & cat >/dev/null; kill $!; rm -f "$0"`
	cmd, in, out, err := a.sbx.Pipe(t.name, t.project, []string{"sh", "-c", script, file})
	if err != nil {
		return nil, "", err
	}
	done := make(chan struct{})
	go func() { r.Run(out); close(done) }()
	return func() {
		time.Sleep(300 * time.Millisecond) // Let the last event through.
		in.Close()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}, settings, nil
}

// ideStream connects the editor's panel to Claude over stdin and stdout.
func (a *app) ideStream(t *target, l ide.Launch) error {
	var env []string
	for _, k := range []string{"CLAUDE_CODE_ENTRYPOINT", "CLAUDE_AGENT_SDK_VERSION", "CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING"} {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	argv := append([]string{"claude"}, l.Args...)
	cmd, in, out, err := a.sbx.Pipe(t.name, t.project, argv, env...)
	if err != nil {
		return err
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	go func() { _, _ = io.Copy(in, os.Stdin); in.Close() }()
	go func() {
		<-stop
		// Claude exits when its input closes; killing sbx could leave it running.
		in.Close()
		time.Sleep(4 * time.Second)
		_ = cmd.Process.Kill()
	}()
	_, copyErr := io.Copy(os.Stdout, out)
	if copyErr != nil {
		in.Close()
	}
	return errors.Join(cmd.Wait(), copyErr)
}

var sessionName = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

// hostSession reports whether a session's history is on the host, which means
// that it was started without crisol.
func hostSession(home, id string) bool {
	if !sessionName.MatchString(id) {
		return false
	}
	m, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", id+".jsonl"))
	return len(m) > 0
}

// resumeOnHost opens an older session without a sandbox, if the user agrees.
func resumeOnHost(args []string, home string) error {
	fmt.Fprint(os.Stderr, "crisol: this session was started without crisol, so its history is on this computer.\n"+
		"Continuing it runs Claude WITHOUT a sandbox. Press Enter to continue, or Ctrl-C to cancel. ")
	if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
		return errors.New("cancelled")
	}
	own := filepath.Join(home, ".local", "share", "crisol", "bin")
	for _, d := range append(filepath.SplitList(os.Getenv("PATH")), filepath.Join(home, ".local", "bin")) {
		p := filepath.Join(d, "claude")
		if st, err := os.Stat(p); filepath.IsAbs(d) && filepath.Clean(d) != own && err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0 {
			return syscall.Exec(p, append([]string{"claude"}, args...), os.Environ())
		}
	}
	return errors.New("claude is not installed on this computer")
}
