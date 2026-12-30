// Package sandbox drives Docker Sandboxes through its sbx command.
package sandbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// Info describes an existing sandbox.
type Info struct {
	Name       string   `json:"name"`
	Agent      string   `json:"agent"`
	Status     string   `json:"status"`
	Workspaces []string `json:"workspaces"`
}

// Spec describes a sandbox to create.
type Spec struct {
	Name, Agent, Project, Memory string
	CPUs                         int
	Mounts, Kits                 []string
	// OwnSkills leaves out the skills that sbx shares, whose read-only folder
	// would hide the user's own.
	OwnSkills bool
}

// SBX runs the sbx command. Progress goes to stderr, never stdout.
type SBX struct{}

func (SBX) output(args ...string) ([]byte, error) {
	out, err := exec.Command("sbx", append([]string{"--no-input"}, args...)...).Output()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return out, fmt.Errorf("sbx %s: %s", args[0], strings.TrimSpace(string(ee.Stderr)))
	}
	if errors.Is(err, exec.ErrNotFound) {
		return out, errors.New("sbx is not installed; run: brew trust docker/tap && brew install docker/tap/sbx")
	}
	return out, err
}

// quiet runs sbx with its output on stderr. sbx refuses to share any folder
// when its Docker session goes stale, typically after the computer sleeps, so
// that failure refreshes the policy and tries once more.
func (s SBX) quiet(args ...string) error {
	denied, err := s.runQuiet(args)
	if err == nil || !denied {
		return err
	}
	fmt.Fprintln(os.Stderr, "crisol: sbx refused to share the folder; refreshing its Docker session")
	if err := s.Refresh(); err != nil {
		return fmt.Errorf("%w\ntry: sbx login", err)
	}
	if denied, err = s.runQuiet(args); denied {
		return fmt.Errorf("%w\nsbx still refuses to share this folder; try: sbx login\n"+
			"if an organization manages your Docker account, its policy may block the folder", err)
	}
	return err
}

func (SBX) runQuiet(args []string) (denied bool, err error) {
	var out bytes.Buffer
	cmd := exec.Command("sbx", append([]string{"--no-input"}, args...)...)
	w := io.MultiWriter(os.Stderr, &out)
	cmd.Stdout, cmd.Stderr = w, w
	if err := cmd.Run(); err != nil {
		return bytes.Contains(out.Bytes(), []byte("mount policy denied")), fmt.Errorf("sbx %s: %w", args[0], err)
	}
	return false, nil
}

// Refresh renews sbx's policy, which needs a working Docker session.
func (s SBX) Refresh() error {
	_, err := s.output("policy", "refresh")
	return err
}

// HasSecret reports whether the host stores a service login that the sandbox
// can use. An empty name checks only logins shared by all sandboxes.
func (s SBX) HasSecret(service, name string) (bool, error) {
	out, err := s.output("secret", "ls", "--json")
	if err != nil {
		return false, err
	}
	var list struct {
		Secrets []struct{ Scope, Name string }
	}
	if err := json.Unmarshal(out, &list); err != nil {
		return false, fmt.Errorf("unexpected output from sbx secret ls: %w", err)
	}
	for _, e := range list.Secrets {
		if e.Name == service && (e.Scope == "global" || name != "" && e.Scope == name) {
			return true, nil
		}
	}
	return false, nil
}

// LinkSecret lets one sandbox use a service with the login that a host
// command prints. The value stays on the host. The command runs whenever the
// login is needed, because logins such as gh's expire after some hours.
func (s SBX) LinkSecret(service, name, command string) error {
	return s.quiet("secret", "set", service, "--sandbox", name, "--force", "--refresh", "on-demand", "--command", command)
}

// ShareSecret is LinkSecret for all sandboxes, including existing ones.
func (s SBX) ShareSecret(service, command string) error {
	return s.quiet("secret", "set", service, "--force", "--refresh", "on-demand", "--command", command)
}

// StoreKey returns a command that asks for an API key and stores it on the
// host. sbx puts it in requests to the hosts that contain the placeholder, from
// any sandbox. An existing key with that placeholder is replaced.
func (SBX) StoreKey(placeholder string, hosts []string) *exec.Cmd {
	args := []string{"secret", "set-custom", "--placeholder", placeholder}
	for _, h := range hosts {
		args = append(args, "--host", h)
	}
	return terminal(args)
}

// StoreKeyValue is StoreKey for a key that is already known. The key is passed
// on stdin, because other programs can see arguments.
func (s SBX) StoreKeyValue(placeholder string, hosts []string, key string) error {
	cmd := s.StoreKey(placeholder, hosts)
	cmd.Args = append(cmd.Args, "--value-stdin")
	cmd.Stdin = strings.NewReader(key)
	return cmd.Run()
}

// DeleteKey removes a key that StoreKey stored.
func (s SBX) DeleteKey(placeholder string) error {
	return s.quiet("secret", "rm", "--placeholder", placeholder, "--force")
}

// Version returns the output of sbx version.
func (s SBX) Version() (string, error) {
	out, err := s.output("version")
	return strings.TrimSpace(string(out)), err
}

// CheckPolicy fails when sbx has no global network policy.
func (s SBX) CheckPolicy() error {
	_, err := s.output("policy", "ls")
	return err
}

// List returns all local sandboxes.
func (s SBX) List() ([]Info, error) {
	out, err := s.output("ls", "--json")
	if err != nil {
		return nil, err
	}
	var list []Info
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("unexpected output from sbx ls: %w", err)
	}
	return list, nil
}

// Ensure creates the sandbox unless it already exists.
func (s SBX) Ensure(spec Spec) error {
	list, err := s.List()
	if err != nil {
		return err
	}
	for _, b := range list {
		if b.Name == spec.Name {
			if len(b.Workspaces) == 0 || b.Workspaces[0] != spec.Project {
				return fmt.Errorf("sandbox %s exists but is not for %s", b.Name, spec.Project)
			}
			return nil
		}
	}
	return s.quiet(createArgs(spec)...)
}

func createArgs(spec Spec) []string {
	args := []string{"create", "--name", spec.Name, "--cpus", strconv.Itoa(spec.CPUs),
		"--memory", spec.Memory}
	if spec.OwnSkills {
		args = append(args, "--skills=off")
	}
	for _, k := range spec.Kits {
		args = append(args, "--kit", k)
	}
	args = append(args, spec.Agent, spec.Project)
	return append(args, spec.Mounts...)
}

// Script runs a shell script inside the sandbox.
func (s SBX) Script(name, script string) error {
	return s.quiet("exec", name, "sh", "-c", script)
}

// Output runs a shell script inside the sandbox and returns what it prints. env
// holds extra NAME=value settings.
func (s SBX) Output(name, script string, env ...string) (string, error) {
	out, err := s.output(append(append([]string{"exec"}, envArgs(env)...), name, "sh", "-c", script)...)
	return string(out), err
}

// AllowNetwork lets one sandbox reach extra hosts. Repeating it is harmless.
func (s SBX) AllowNetwork(name string, hosts []string) error {
	_, err := s.output("policy", "allow", "network", "--sandbox", name, strings.Join(hosts, ","))
	return err
}

// Check runs argv inside the sandbox and reports whether it succeeded.
func (s SBX) Check(name string, argv []string) bool {
	_, err := s.output(append([]string{"exec", name}, argv...)...)
	return err == nil
}

// Kill ends the process whose id is in a file inside the sandbox. It works
// even if the editor kills crisol meanwhile.
func (SBX) Kill(name, pidFile string) error {
	cmd := exec.Command("sbx", "--no-input", "exec", name, "sh", "-c", `kill "$(cat "$0")"`, pidFile)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Run()
}

// Stop stops a sandbox and keeps its contents.
func (s SBX) Stop(name string) error { return s.quiet("stop", name) }

// Remove deletes sandboxes and their contents, even while in use.
func (s SBX) Remove(names []string) error {
	return s.quiet(append([]string{"rm", "--force"}, names...)...)
}

// Attach returns a command that opens the sandbox's own agent UI. env holds
// extra NAME=value settings.
func (SBX) Attach(name string, args []string, env ...string) *exec.Cmd {
	a := append([]string{"run", "--name", name}, envArgs(env)...)
	if len(args) > 0 {
		a = append(append(a, "--"), args...)
	}
	return terminal(a)
}

// Terminal returns a command that runs argv interactively in the sandbox.
// env holds extra NAME=value settings.
func (SBX) Terminal(name, dir string, argv []string, env ...string) *exec.Cmd {
	args := append([]string{"exec", "-i", "-t", "-w", dir}, envArgs(env)...)
	return terminal(append(append(args, name), argv...))
}

func envArgs(env []string) (args []string) {
	for _, e := range env {
		args = append(args, "-e", e)
	}
	return args
}

func terminal(args []string) *exec.Cmd {
	cmd := exec.Command("sbx", args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd
}

// Pipe starts argv in the sandbox with its stdin and stdout connected. env
// holds extra NAME=value settings.
func (SBX) Pipe(name, dir string, argv []string, env ...string) (*exec.Cmd, io.WriteCloser, io.ReadCloser, error) {
	args := append([]string{"--no-input", "exec", "-i", "-w", dir}, envArgs(env)...)
	cmd := exec.Command("sbx", append(append(args, name), argv...)...)
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, nil, err
	}
	return cmd, in, out, cmd.Start()
}
