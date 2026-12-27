package ide

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type hook struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout,omitempty"`
}

type hookGroup struct {
	Matcher string `json:"matcher,omitempty"`
	Hooks   []hook `json:"hooks"`
}

// Relay reports what Claude does in the sandbox to the editor's own hooks,
// which run on the host.
//
// The sandbox is not trusted. It can only say that one of the editor's hooks
// fired: the commands come from the editor's settings file, and each event is
// rebuilt here from a few checked fields.
type Relay struct {
	project, home string
	hooks         map[string][]hook
	groups        map[string][]hookGroup
}

// NewRelay reads the hooks from the settings file that the editor passed.
func NewRelay(settings, project, home string) (*Relay, error) {
	data, err := os.ReadFile(settings)
	if err != nil {
		return nil, err
	}
	var s struct {
		Hooks map[string][]hookGroup `json:"hooks"`
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", settings, err)
	}
	r := &Relay{project: project, home: home, hooks: map[string][]hook{}, groups: map[string][]hookGroup{}}
	for event, groups := range s.Hooks {
		if !eventName.MatchString(event) {
			continue
		}
		for _, g := range groups {
			for _, h := range g.Hooks {
				if h.Type == "command" && h.Command != "" {
					r.hooks[event] = append(r.hooks[event], h)
					r.groups[event] = append(r.groups[event], hookGroup{Matcher: g.Matcher})
				}
			}
		}
	}
	return r, nil
}

// Settings returns Claude settings whose hooks append events to file, a path
// inside the sandbox.
func (r *Relay) Settings(file string) (string, error) {
	out := map[string][]hookGroup{}
	for event, groups := range r.groups {
		for i, g := range groups {
			g.Hooks = []hook{{Type: "command", Timeout: 5, Command: fmt.Sprintf(
				`e=$(jq -c '{session_id,tool_name,message,notification_type,permission_mode,stop_hook_active,prompt:(.prompt//""|tostring|.[:2000]),tool_input:{file_path:.tool_input.file_path?}}') && printf '%%s %%s %%s\n' %s %d "$e" >>%s`,
				event, i, file)}}
			out[event] = append(out[event], g)
		}
	}
	b, err := json.Marshal(map[string]any{"hooks": out})
	return string(b), err
}

var (
	eventName = regexp.MustCompile(`^[A-Za-z]{1,40}$`)
	sessionID = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
	plainName = regexp.MustCompile(`^[A-Za-z0-9_-]{0,64}$`)
	notAlnum  = regexp.MustCompile(`[^A-Za-z0-9]`)
)

// Run passes events from the sandbox to the editor until in ends.
func (r *Relay) Run(in io.Reader) {
	lines := bufio.NewScanner(in)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		command, payload, ok := r.event(lines.Text())
		if !ok {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
		cmd.Dir, cmd.Stdin = r.project, strings.NewReader(payload)
		_ = cmd.Run() // A missed status update must not disturb the session.
		cancel()
	}
	// Keep the sandbox from blocking if a line was too long.
	_, _ = io.Copy(io.Discard, in)
}

func (r *Relay) event(line string) (command, payload string, ok bool) {
	parts := strings.SplitN(line, " ", 3)
	if len(parts) != 3 {
		return "", "", false
	}
	i, err := strconv.Atoi(parts[1])
	if err != nil || i < 0 || i >= len(r.hooks[parts[0]]) {
		return "", "", false
	}
	var e struct {
		SessionID        string `json:"session_id"`
		ToolName         string `json:"tool_name"`
		Message          string `json:"message"`
		NotificationType string `json:"notification_type"`
		PermissionMode   string `json:"permission_mode"`
		StopHookActive   bool   `json:"stop_hook_active"`
		Prompt           string `json:"prompt"`
		ToolInput        struct {
			FilePath string `json:"file_path"`
		} `json:"tool_input"`
	}
	if json.Unmarshal([]byte(parts[2]), &e) != nil || !sessionID.MatchString(e.SessionID) ||
		!plainName.MatchString(e.ToolName) || !plainName.MatchString(e.NotificationType) || !plainName.MatchString(e.PermissionMode) {
		return "", "", false
	}
	out := map[string]any{
		"session_id": e.SessionID, "hook_event_name": parts[0], "cwd": r.project,
		// Where Claude would keep this session on the host. It does not exist.
		"transcript_path": filepath.Join(r.home, ".claude", "projects",
			notAlnum.ReplaceAllString(r.project, "-"), e.SessionID+".jsonl"),
		"stop_hook_active": e.StopHookActive,
	}
	for k, v := range map[string]string{"tool_name": e.ToolName, "message": e.Message,
		"notification_type": e.NotificationType, "permission_mode": e.PermissionMode, "prompt": e.Prompt} {
		if v != "" {
			out[k] = v
		}
	}
	if e.ToolName != "" {
		input := map[string]string{}
		if f := e.ToolInput.FilePath; f != "" && inside(f, r.project) {
			input["file_path"] = f
		}
		out["tool_input"] = input
	}
	b, err := json.Marshal(out)
	return r.hooks[parts[0]][i].Command, string(b), err == nil
}
