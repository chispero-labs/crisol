// Package cli implements the crisol commands.
package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/chispero-labs/crisol/internal/acp"
	"github.com/chispero-labs/crisol/internal/config"
	"github.com/chispero-labs/crisol/internal/project"
	"github.com/chispero-labs/crisol/internal/sandbox"
)

const usage = `crisol runs AI coding agents in isolated sandboxes.

Usage:
  crisol <agent> [folder] [-- agent args]   open an agent in its sandbox
  crisol login <agent> [folder]             sign in to an agent
  crisol key ls|add|rm [provider] [name]    manage API keys, several per provider
  crisol usage [claude|provider]            show what your plan and API keys have used
  crisol setup <agent> [folder]             create the sandbox ahead of time
  crisol acp <agent> [--project folder]     serve the agent to an editor over ACP
  crisol ide [install|uninstall] [editor]   run your editors' own Claude in sandboxes
  crisol stop <agent> [folder]              stop a sandbox, keeping its contents
  crisol rm <agent> [folder]                delete a sandbox, after asking
  crisol rm --stopped                       delete all stopped sandboxes, after asking
  crisol ls                                 list crisol's sandboxes
  crisol agents                             list the available agents
  crisol doctor                             check that everything is ready
  crisol update                             update crisol (same as brew upgrade)
  crisol version                            show the version

The folder defaults to the current one. Settings: ~/.config/crisol/config.toml
`

var commands = []string{"login", "key", "usage", "setup", "acp", "ide", "stop", "rm", "ls", "agents", "doctor", "update", "version", "help"}

type app struct {
	sbx     sandbox.SBX
	cfg     *config.Config
	confDir string
	version string
}

// Run executes a command and returns the process exit code.
func Run(args []string, version string) int {
	err := run(args, version)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() > 0 {
		return exit.ExitCode()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "crisol:", err)
		return 1
	}
	return 0
}

func run(args []string, version string) error {
	if len(args) == 0 {
		fmt.Print(usage)
		return nil
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	case "version", "--version":
		fmt.Println("crisol", version)
		return nil
	case "update":
		return update()
	}
	dir, err := config.Dir()
	if err != nil {
		return err
	}
	cfg, err := config.Load(dir)
	if err != nil {
		return err
	}
	for _, name := range cfg.Names() {
		if slices.Contains(commands, name) {
			return fmt.Errorf("agent name %q is a crisol command; rename it in the config", name)
		}
	}
	a := &app{cfg: cfg, confDir: dir, version: version}
	switch cmd {
	case "agents":
		for _, n := range cfg.Names() {
			fmt.Println(n)
		}
		return nil
	case "ls":
		return a.list()
	case "doctor":
		return a.doctor()
	case "setup":
		t, err := a.target(rest)
		if err != nil {
			return err
		}
		return a.prepare(t)
	case "login":
		t, err := a.target(rest)
		if err != nil {
			return err
		}
		return a.login(t)
	case "key":
		return a.key(rest)
	case "usage":
		return a.usage(rest, os.Stdout)
	case "stop":
		t, err := a.target(rest)
		if err != nil {
			return err
		}
		return a.sbx.Stop(t.name)
	case "rm":
		return a.remove(rest, os.Stdin, os.Stdout)
	case "acp":
		return a.acp(rest)
	case "ide":
		return a.ide(rest)
	default:
		return a.open(args)
	}
}

type target struct {
	agent   config.Agent
	project string
	name    string
	env     []string // NAME=value settings for the agent
}

func (a *app) target(args []string) (*target, error) {
	if len(args) == 0 {
		return nil, fmt.Errorf("which agent? one of: %s", strings.Join(a.cfg.Names(), ", "))
	}
	if len(args) > 2 {
		return nil, fmt.Errorf("unexpected argument %q", args[2])
	}
	agent, ok := a.cfg.Agents[args[0]]
	if !ok {
		return nil, fmt.Errorf("unknown command or agent %q; run crisol help", args[0])
	}
	dir := "."
	if len(args) == 2 {
		dir = args[1]
	}
	path, err := project.Resolve(dir, a.confDir)
	if err != nil {
		return nil, err
	}
	return &target{agent: agent, project: path, name: project.SandboxName(args[0], path)}, nil
}

// prepare creates the sandbox if needed and runs the agent's install script.
func (a *app) prepare(t *target) error {
	var mounts []string
	for _, m := range t.agent.Mounts {
		arg, err := config.MountArg(m)
		if err != nil {
			return err
		}
		mounts = append(mounts, arg)
	}
	var share string
	if t.agent.Sandbox == "claude" {
		shared, script, err := shareClaude(a.cfg.ShareClaude)
		if err != nil {
			return err
		}
		mounts, share = append(mounts, shared...), script+modeScript(t.agent.PermissionMode())
	}
	err := a.sbx.Ensure(sandbox.Spec{
		Name: t.name, Agent: t.agent.Sandbox, Project: t.project,
		CPUs: a.cfg.CPUs, Memory: a.cfg.Memory, Mounts: mounts, Kits: t.agent.Kits,
		OwnSkills: t.agent.Sandbox == "claude" && slices.Contains(a.cfg.ShareClaude, "skills"),
	})
	if err != nil {
		return err
	}
	if len(t.agent.Network) > 0 {
		if err := a.sbx.AllowNetwork(t.name, t.agent.Network); err != nil {
			return err
		}
	}
	a.linkSecrets(t)
	if a.cfg.ShareGit {
		share += shareGit(t.project)
	}
	if ok, err := a.sbx.HasSecret("github", t.name); err == nil && ok {
		share += githubOverHTTPS
	}
	// Always run something, so that the sandbox is started here, where a stale
	// Docker session is repaired.
	if err := a.sbx.Script(t.name, share+"true"); err != nil || t.agent.Install == "" {
		return err
	}
	return a.sbx.Script(t.name, t.agent.Install)
}

// linkSecrets gives the sandbox the configured logins that it lacks. The agent
// can work without them, so a failure is only reported.
func (a *app) linkSecrets(t *target) {
	secrets := a.cfg.SecretsFor(t.agent)
	for _, service := range slices.Sorted(maps.Keys(secrets)) {
		ok, err := a.sbx.HasSecret(service, t.name)
		if err == nil && !ok {
			err = a.sbx.LinkSecret(service, t.name, secrets[service])
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "crisol: continuing without the %s login: %v\n", service, err)
		}
	}
}

func (a *app) open(args []string) error {
	var extra []string
	if i := slices.Index(args, "--"); i >= 0 {
		args, extra = args[:i], args[i+1:]
	}
	t, err := a.target(args)
	if err != nil {
		return err
	}
	if err := a.useKeys(t); err != nil {
		return err
	}
	if err := a.prepare(t); err != nil {
		return err
	}
	var cmd *exec.Cmd
	if command := terminalCommand(t.agent); len(command) > 0 {
		cmd = a.sbx.Terminal(t.name, t.project, append(slices.Clone(command), extra...), t.env...)
	} else {
		cmd = a.sbx.Attach(t.name, extra, t.env...)
	}
	// Ctrl-C belongs to the agent.
	signal.Ignore(os.Interrupt)
	return cmd.Run()
}

func (a *app) acp(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: crisol acp <agent> [--project folder]")
	}
	flags := flag.NewFlagSet("acp", flag.ContinueOnError)
	dir := flags.String("project", ".", "project folder to share with the agent")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	t, err := a.target([]string{args[0], *dir})
	if err != nil {
		return fmt.Errorf("%w (use --project to choose the folder)", err)
	}
	if len(t.agent.ACP) == 0 {
		return fmt.Errorf("agent %q has no acp command configured", args[0])
	}
	if err := a.useKeys(t); err != nil {
		return err
	}
	if err := a.prepare(t); err != nil {
		return err
	}
	cmd, in, out, err := a.sbx.Pipe(t.name, t.project, t.agent.ACP, t.env...)
	if err != nil {
		return err
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	editor := &notifyEOF{r: os.Stdin, done: make(chan struct{})}
	finished := make(chan struct{})
	defer close(finished)
	go func() {
		select {
		case <-stop:
			in.Close()
		case <-editor.done:
		case <-finished:
			return
		}
		// Closing its stdin asks the agent to exit; don't wait forever.
		select {
		case <-time.After(10 * time.Second):
			_ = cmd.Process.Kill()
		case <-finished:
		}
	}()
	b := &acp.Bridge{Project: t.project, Log: log.New(os.Stderr, "crisol: ", 0)}
	if err := b.Run(editor, os.Stdout, in, out); err != nil {
		in.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}
	return cmd.Wait()
}

// notifyEOF closes done when the editor disconnects.
type notifyEOF struct {
	r      io.Reader
	done   chan struct{}
	closed bool
}

func (n *notifyEOF) Read(p []byte) (int, error) {
	c, err := n.r.Read(p)
	if err != nil && !n.closed {
		n.closed = true
		close(n.done)
	}
	return c, err
}

func (a *app) table(out io.Writer, boxes []sandbox.Info) {
	w := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	fmt.Fprintln(w, "AGENT\tSTATUS\tPROJECT\tSANDBOX")
	for _, b := range boxes {
		folder := ""
		if len(b.Workspaces) > 0 {
			folder = b.Workspaces[0]
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", a.agentOf(b, folder), b.Status, folder, b.Name)
	}
	w.Flush()
}

// agentOf names the agent as in the config. sbx only knows the kit, which is
// "shell" for several agents.
func (a *app) agentOf(b sandbox.Info, folder string) string {
	for _, n := range a.cfg.Names() {
		if project.SandboxName(n, folder) == b.Name {
			return n
		}
	}
	return b.Agent
}

func (a *app) doctor() error {
	failed := false
	check := func(name, hint string, err error) {
		if err == nil {
			fmt.Println("ok    ", name)
			return
		}
		failed = true
		fmt.Printf("FAILED %s: %v\n", name, err)
		if hint != "" {
			fmt.Println("       try:", hint)
		}
	}
	fmt.Println("ok     config:", filepath.Join(a.confDir, "config.toml"))
	v, err := a.sbx.Version()
	check("sbx installed "+v, "", err)
	if err == nil {
		_, err = a.sbx.List()
		check("sbx running", "sbx diagnose", err)
		check("sbx Docker session", "sbx login", a.sbx.Refresh())
		check("sbx network policy", "sbx policy init balanced", a.sbx.CheckPolicy())
	}
	for _, n := range a.cfg.Names() {
		for _, m := range a.cfg.Agents[n].Mounts {
			_, err := config.MountArg(m)
			check(n+" mount "+m, "", err)
		}
	}
	if !failed {
		fmt.Println("\nLogins kept on this computer and shared by all projects:")
		for _, n := range a.cfg.Names() {
			if s := a.cfg.Agents[n].Secret; s != "" {
				state := "no"
				if ok, err := a.sbx.HasSecret(s, ""); err != nil {
					return err
				} else if ok {
					state = "yes"
				}
				fmt.Printf("  %-10s %s\n", n, state)
			}
		}
		for _, s := range slices.Sorted(maps.Keys(a.cfg.Secrets)) {
			fmt.Printf("  %-10s added to each sandbox, from: %s\n", s, a.cfg.Secrets[s])
		}
		fmt.Println("\nAPI keys kept on this computer:")
		if err := a.listKeys(); err != nil {
			return err
		}
		fmt.Println()
		fmt.Println("Other logins are kept inside each project's sandbox, so sbx secret ls does not show them.")
	}
	if failed {
		return errors.New("some checks failed")
	}
	return nil
}

func update() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	if !strings.Contains(exe, "/Caskroom/") {
		return errors.New("this copy was not installed with Homebrew; get the latest release from https://github.com/chispero-labs/crisol/releases")
	}
	for _, args := range [][]string{{"update"}, {"upgrade", "--cask", "chispero-labs/tap/crisol"}} {
		cmd := exec.Command("brew", args...)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			return err
		}
	}
	return nil
}
