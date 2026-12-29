package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// login signs in to an agent. Where sbx supports it, the login stays on the
// host and the agent only ever sees a placeholder.
func (a *app) login(t *target) error {
	ag := t.agent
	if ag.Secret == "" && len(ag.Login) == 0 {
		return errors.New("this agent has no login configured; open it and sign in there")
	}
	if ag.Secret != "" {
		ok, err := a.sbx.HasSecret(ag.Secret, t.name)
		if err != nil {
			return err
		}
		if ok {
			fmt.Printf("Already signed in. To start again, run: sbx secret ls, then sbx secret rm %s\n", ag.Secret)
			return nil
		}
	}
	if err := a.prepare(t); err != nil {
		return err
	}
	if ag.SecretCommand != "" {
		return a.link(t, os.Stdin, os.Stdout)
	}
	if len(ag.Status) > 0 && a.sbx.Check(t.name, ag.Status) {
		fmt.Println("Already signed in for this project.")
		return nil
	}
	if err := a.sbx.Terminal(t.name, t.project, ag.Login).Run(); err != nil {
		return err
	}
	if ag.Secret == "" {
		fmt.Println("This login is kept inside this project's sandbox, so sbx secret ls does not show it.")
		fmt.Println("Other projects need their own, and removing the sandbox removes it.")
		return nil
	}
	ok, err := a.sbx.HasSecret(ag.Secret, t.name)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("the login did not finish; try again, or open the agent and sign in there")
	}
	fmt.Println("Signed in. The login is kept on this computer and works in all projects.")
	return nil
}

// link connects a host login to one sandbox, after asking: the agent cannot
// read the login, but it can act with it.
func (a *app) link(t *target, in io.Reader, out io.Writer) error {
	fmt.Fprintf(out, `This lets the agent in %s use your %s login, taken from:
  %s
The agent cannot read the login. sbx adds it to requests to the %[2]s service
only, and only from this project's sandbox.
Continue? [y/N] `, t.project, t.agent.Secret, t.agent.SecretCommand)
	answer, _ := bufio.NewReader(in).ReadString('\n')
	if s := strings.ToLower(strings.TrimSpace(answer)); s != "y" && s != "yes" {
		return errors.New("cancelled")
	}
	return a.sbx.LinkSecret(t.agent.Secret, t.name, t.agent.SecretCommand)
}
