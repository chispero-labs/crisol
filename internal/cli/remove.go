package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/chispero-labs/crisol/internal/project"
	"github.com/chispero-labs/crisol/internal/sandbox"
)

const removeUsage = "usage: crisol rm <agent> [folder], crisol rm <sandbox name>... or crisol rm --stopped; add --yes to skip the question"

// remove deletes sandboxes after showing them and asking.
func (a *app) remove(args []string, in io.Reader, out io.Writer) error {
	var yes, stopped bool
	var rest []string
	for _, arg := range args {
		switch {
		case arg == "--yes" || arg == "-y":
			yes = true
		case arg == "--stopped":
			stopped = true
		case strings.HasPrefix(arg, "-"):
			return fmt.Errorf("unknown option %q\n%s", arg, removeUsage)
		default:
			rest = append(rest, arg)
		}
	}
	if stopped == (len(rest) > 0) {
		return errors.New(removeUsage)
	}
	boxes, err := a.owned()
	if err != nil {
		return err
	}
	var chosen []sandbox.Info
	if stopped {
		for _, b := range boxes {
			if b.Status == "stopped" {
				chosen = append(chosen, b)
			}
		}
		if len(chosen) == 0 {
			fmt.Fprintln(out, "No stopped sandboxes.")
			return nil
		}
	} else {
		names := rest
		if !strings.HasPrefix(rest[0], project.SandboxPrefix) {
			t, err := a.target(rest)
			if err != nil {
				return err
			}
			names = []string{t.name}
		}
		for _, name := range names {
			b, ok := find(boxes, name)
			if !ok {
				return fmt.Errorf("there is no sandbox %s; see crisol ls", name)
			}
			chosen = append(chosen, b)
		}
	}
	a.table(out, chosen)
	fmt.Fprint(out, `
This deletes everything kept only inside: conversations, installed tools and
logins that are not on this computer. Your project folders are not touched.
`)
	if !yes {
		fmt.Fprint(out, "Continue? [y/N] ")
		answer, _ := bufio.NewReader(in).ReadString('\n')
		if s := strings.ToLower(strings.TrimSpace(answer)); s != "y" && s != "yes" {
			return errors.New("cancelled")
		}
	}
	names := make([]string, len(chosen))
	for i, b := range chosen {
		names[i] = b.Name
	}
	return a.sbx.Remove(names)
}

// owned lists the sandboxes that crisol made.
func (a *app) owned() ([]sandbox.Info, error) {
	boxes, err := a.sbx.List()
	if err != nil {
		return nil, err
	}
	var own []sandbox.Info
	for _, b := range boxes {
		if strings.HasPrefix(b.Name, project.SandboxPrefix) {
			own = append(own, b)
		}
	}
	return own, nil
}

func find(boxes []sandbox.Info, name string) (sandbox.Info, bool) {
	for _, b := range boxes {
		if b.Name == name {
			return b, true
		}
	}
	return sandbox.Info{}, false
}

func (a *app) list() error {
	boxes, err := a.owned()
	if err != nil {
		return err
	}
	a.table(os.Stdout, boxes)
	return nil
}
