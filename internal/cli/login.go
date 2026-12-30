package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/chispero-labs/crisol/internal/config"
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
	if ag.SecretCommand != "" || ag.Key != "" {
		choice, err := askScope(ag, os.Stdin, os.Stdout)
		if err != nil {
			return err
		}
		if choice == withBrowser {
			return a.addPlanKey(ag.Key)
		}
		if choice == allProjects {
			if ag.Key != "" {
				return a.addKey(ag.Key, defaultKey)
			}
			if err := a.sbx.ShareSecret(ag.Secret, ag.SecretCommand); err != nil {
				return err
			}
			fmt.Println("Signed in for all projects.")
			return nil
		}
	}
	if err := a.prepare(t); err != nil {
		return err
	}
	if ag.SecretCommand != "" {
		return a.sbx.LinkSecret(ag.Secret, t.name, ag.SecretCommand)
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

type scope int

const (
	thisProject scope = iota
	allProjects
	withBrowser // for all projects too
)

// askScope asks whether a login is for all projects. Agents cannot read such a
// login, but every sandbox can act with it, so it is never the default.
func askScope(ag config.Agent, in io.Reader, out io.Writer) (scope, error) {
	choices := []scope{allProjects, thisProject}
	if ag.SecretCommand != "" {
		fmt.Fprintf(out, `This uses your %s login on this computer, taken from:
  %s
Agents cannot read it. sbx adds it to requests to the %[1]s service only.

  1) all projects: every sandbox can use it, whichever agent it runs
  2) this project only
`, ag.Secret, ag.SecretCommand)
	} else if p := config.Providers[ag.Key]; p.Console != "" {
		choices = []scope{withBrowser, allProjects, thisProject}
		fmt.Fprintf(out, `How do you want to sign in?

  1) all projects, with your subscription. You sign in with the browser, which
     creates an API key for your plan.
  2) all projects, with an API key that you paste.
     Get a key %s
  3) this project only, with a login kept inside its sandbox

With 1 and 2 the key is kept on this computer. Agents that use this provider can
act with it, but only see a placeholder.
`, p.Help)
	} else {
		fmt.Fprintf(out, `How do you want to sign in?

  1) all projects, with an API key kept on this computer. Agents that use this
     provider can act with it, but only see a placeholder.
     Get a key %s
  2) this project only, with a login kept inside its sandbox
`, p.Help)
	}
	fmt.Fprint(out, "Choose a number, or press Enter to cancel: ")
	answer, _ := bufio.NewReader(in).ReadString('\n')
	for i, choice := range choices {
		if strings.TrimSpace(answer) == strconv.Itoa(i+1) {
			return choice, nil
		}
	}
	return 0, errors.New("cancelled")
}
