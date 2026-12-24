// Package acp filters Agent Client Protocol traffic between an editor on the
// host and an agent in a sandbox.
//
// The agent is untrusted. ACP lets an agent ask the editor to run terminals
// and to read or write files, and the editor does so on the host. The bridge
// therefore only forwards an explicit list of agent methods, and removes login
// methods that carry commands for the editor to run.
package acp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"sync"

	"github.com/chispero-labs/crisol/internal/project"
)

const maxMessage = 64 << 20

// Methods an agent may call on the editor.
var agentMethods = map[string]bool{
	"session/update":             true,
	"session/request_permission": true,
	"$/cancel_request":           true,
}

type message = map[string]json.RawMessage

// Bridge connects one editor to one agent for a single project.
type Bridge struct {
	Project string // resolved project path
	Log     *log.Logger

	mu     sync.Mutex
	initID string // id of the editor's pending initialize request
}

// lineWriter writes whole messages, safely from several goroutines.
type lineWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lineWriter) send(m message) error {
	b, err := encode(m)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	_, err = l.w.Write(b)
	return err
}

func encode(v any) ([]byte, error) {
	var buf bytes.Buffer
	e := json.NewEncoder(&buf)
	e.SetEscapeHTML(false)
	err := e.Encode(v) // ends with a newline
	return buf.Bytes(), err
}

func raw(v any) json.RawMessage {
	b, err := encode(v)
	if err != nil {
		panic(err) // only called with plain maps and strings
	}
	return bytes.TrimSpace(b)
}

func failure(id json.RawMessage, code int, text string) message {
	return message{"jsonrpc": raw("2.0"), "id": id, "error": raw(map[string]any{"code": code, "message": text})}
}

// Run forwards messages until the agent closes its output. When the editor
// disconnects, agentIn is closed so that the agent can exit.
func (b *Bridge) Run(editorIn io.Reader, editorOut io.Writer, agentIn io.WriteCloser, agentOut io.Reader) error {
	editor, agent := &lineWriter{w: editorOut}, &lineWriter{w: agentIn}
	go func() {
		defer agentIn.Close()
		err := each(editorIn, func(m message) error {
			out, reply := b.fromEditor(m)
			if reply != nil {
				return editor.send(reply)
			}
			if out == nil {
				return nil
			}
			return agent.send(out)
		}, b.Log)
		if err != nil {
			b.Log.Printf("editor connection: %v", err)
		}
	}()
	return each(agentOut, func(m message) error {
		out, reply := b.fromAgent(m)
		if reply != nil {
			return agent.send(reply)
		}
		if out == nil {
			return nil
		}
		return editor.send(out)
	}, b.Log)
}

func each(r io.Reader, f func(message) error, l *log.Logger) error {
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 64<<10), maxMessage)
	for s.Scan() {
		line := bytes.TrimSpace(s.Bytes())
		if len(line) == 0 {
			continue
		}
		var m message
		// Messages are always decoded and re-encoded, so both sides see
		// exactly what was checked here.
		if err := json.Unmarshal(line, &m); err != nil || m == nil {
			l.Print("dropped a line that is not a JSON-RPC message")
			continue
		}
		if err := f(m); err != nil {
			return err
		}
	}
	return s.Err()
}

// fromEditor returns the message to forward, or a reply to send back instead.
// Both are nil when the message is dropped.
func (b *Bridge) fromEditor(m message) (out, reply message) {
	var method string
	if _, ok := m["method"]; !ok || json.Unmarshal(m["method"], &method) != nil {
		return m, nil
	}
	params := message{}
	if p, ok := m["params"]; ok && json.Unmarshal(p, &params) != nil || params == nil {
		return m, nil
	}
	if method == "initialize" {
		b.mu.Lock()
		b.initID = string(m["id"])
		b.mu.Unlock()
		params["clientCapabilities"] = raw(map[string]any{
			"fs":       map[string]bool{"readTextFile": false, "writeTextFile": false},
			"terminal": false,
		})
		m["params"] = raw(params)
		return m, nil
	}
	if err := b.checkSession(params); err != nil {
		if id, ok := m["id"]; ok {
			return nil, failure(id, -32602, "crisol: "+err.Error())
		}
		b.Log.Printf("dropped %s: %v", method, err)
		return nil, nil
	}
	if _, ok := m["params"]; ok {
		m["params"] = raw(params)
	}
	return m, nil
}

// checkSession keeps session folders inside the project and removes the
// editor's MCP servers, which could give the agent access to the host.
func (b *Bridge) checkSession(params message) error {
	if v, ok := params["cwd"]; ok && string(v) != "null" {
		var dir string
		if err := json.Unmarshal(v, &dir); err != nil {
			return errors.New("cwd must be a string")
		}
		dir, err := b.within(dir)
		if err != nil {
			return err
		}
		params["cwd"] = raw(dir)
	}
	if v, ok := params["additionalDirectories"]; ok && string(v) != "null" {
		var dirs []string
		if err := json.Unmarshal(v, &dirs); err != nil {
			return errors.New("additionalDirectories must be a list of strings")
		}
		for i := range dirs {
			d, err := b.within(dirs[i])
			if err != nil {
				return err
			}
			dirs[i] = d
		}
		params["additionalDirectories"] = raw(dirs)
	}
	if v, ok := params["mcpServers"]; ok {
		if s := string(v); s != "[]" && s != "null" {
			b.Log.Print("removed the editor's MCP servers from the session")
		}
		params["mcpServers"] = raw([]string{})
	}
	return nil
}

func (b *Bridge) within(dir string) (string, error) {
	path, err := project.Canonical(dir)
	if err != nil {
		return "", err
	}
	if !project.Contains(b.Project, path) {
		return "", fmt.Errorf("%s is outside this sandbox's project %s", path, b.Project)
	}
	return path, nil
}

// fromAgent returns the message to forward, or a reply to send to the agent.
// Both are nil when the message is dropped.
func (b *Bridge) fromAgent(m message) (out, reply message) {
	if v, ok := m["method"]; ok {
		var method string
		if json.Unmarshal(v, &method) == nil && agentMethods[method] {
			return m, nil
		}
		b.Log.Printf("blocked agent method %.100q", method)
		if id, ok := m["id"]; ok {
			return nil, failure(id, -32601, "crisol: method not available in the sandbox")
		}
		return nil, nil
	}
	b.mu.Lock()
	isInit := b.initID != "" && string(m["id"]) == b.initID
	b.mu.Unlock()
	// The check on authMethods covers an agent that disguises the reply's id.
	var result message
	if v, ok := m["result"]; ok && json.Unmarshal(v, &result) == nil && result != nil {
		if _, ok := result["authMethods"]; ok || isInit {
			result["authMethods"] = safeAuth(result["authMethods"])
			m["result"] = raw(result)
		}
	}
	return m, nil
}

// safeAuth keeps only the descriptive fields of login methods. Others, such as
// _meta.terminal-auth, hold commands that an editor may run on the host.
func safeAuth(v json.RawMessage) json.RawMessage {
	var methods []message
	_ = json.Unmarshal(v, &methods)
	safe := []message{}
	for _, a := range methods {
		if t, ok := a["type"]; ok && string(t) != `"agent"` {
			continue
		}
		keep := message{}
		for _, k := range []string{"id", "name", "description"} {
			if f, ok := a[k]; ok {
				keep[k] = f
			}
		}
		safe = append(safe, keep)
	}
	return raw(safe)
}
