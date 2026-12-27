// Package ide lets editors that start the claude command run it in a sandbox.
package ide

import (
	"path/filepath"
	"slices"
	"strings"
)

// Launch is an editor's claude command line, adapted to the sandbox.
type Launch struct {
	Args     []string // arguments that work inside the sandbox
	Dropped  []string // flags removed because they refer to the host
	Settings string   // host settings file that the editor passed, if any
	Resume   string   // session to resume, if any
	HasMode  bool     // the editor chose a permission mode
}

// Flags whose values are host files or folders.
var pathFlags = []string{"--settings", "--plugin-dir", "--mcp-config", "--add-dir",
	"--append-system-prompt-file", "--system-prompt-file", "--debug-file"}

// Of those, the ones that take several values.
var listFlags = []string{"--mcp-config", "--add-dir"}

// Adapt removes what cannot work in the sandbox: paths outside the project and
// instructions for commands that exist only on the host.
func Adapt(args []string, project string) Launch {
	var l Launch
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			l.Args = append(l.Args, args[i:]...)
			break
		}
		flag, value, inline := strings.Cut(arg, "=")
		if !strings.HasPrefix(flag, "-") {
			l.Args = append(l.Args, arg)
			continue
		}
		next := func() {
			if !inline && i+1 < len(args) {
				i++
				value = args[i]
			}
		}
		put := func(v string) {
			if inline {
				l.Args = append(l.Args, flag+"="+v)
			} else {
				l.Args = append(l.Args, flag, v)
			}
		}
		switch {
		case flag == "--ide":
			l.Dropped = append(l.Dropped, flag)
		case flag == "--append-system-prompt":
			next()
			if strings.Contains(value, "air-ide") {
				l.Dropped = append(l.Dropped, flag)
			} else {
				put(value)
			}
		case slices.Contains(pathFlags, flag):
			next()
			values := []string{value}
			for slices.Contains(listFlags, flag) && !inline && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				values = append(values, args[i])
			}
			var keep []string
			for _, v := range values {
				if strings.HasPrefix(strings.TrimSpace(v), "{") || inside(v, project) {
					keep = append(keep, v)
				} else if flag == "--settings" {
					l.Settings = v
				}
			}
			if len(keep) < len(values) {
				l.Dropped = append(l.Dropped, flag)
			}
			if len(keep) > 0 {
				put(keep[0])
				l.Args = append(l.Args, keep[1:]...)
			}
		case flag == "--resume" || flag == "-r" || flag == "--session-id":
			// --resume may come without a value, to show a list.
			if !inline && (i+1 >= len(args) || strings.HasPrefix(args[i+1], "-")) {
				l.Args = append(l.Args, arg)
				continue
			}
			next()
			if flag != "--session-id" {
				l.Resume = value
			}
			put(value)
		default:
			if flag == "--permission-mode" || flag == "--dangerously-skip-permissions" {
				l.HasMode = true
			}
			l.Args = append(l.Args, arg)
		}
	}
	return l
}

func inside(path, project string) bool {
	if !filepath.IsAbs(path) {
		path = filepath.Join(project, path)
	}
	rel, err := filepath.Rel(project, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}
