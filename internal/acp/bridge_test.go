package acp

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newBridge(t *testing.T) *Bridge {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &Bridge{Project: dir, Log: log.New(io.Discard, "", 0)}
}

func parse(t *testing.T, s string) message {
	t.Helper()
	var m message
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func text(t *testing.T, m message) string {
	t.Helper()
	b, err := encode(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAgentCannotReachHost(t *testing.T) {
	b := newBridge(t)
	for _, method := range []string{`"terminal/create"`, `"fs/read_text_file"`, `"fs/write_text_file"`, `"_ext/run"`, `null`, `7`} {
		out, reply := b.fromAgent(parse(t, `{"jsonrpc":"2.0","id":1,"method":`+method+`,"params":{}}`))
		if out != nil || reply == nil || !strings.Contains(text(t, reply), "-32601") {
			t.Errorf("%s: out=%v reply=%v", method, out, reply)
		}
		if out, reply = b.fromAgent(parse(t, `{"jsonrpc":"2.0","method":`+method+`}`)); out != nil || reply != nil {
			t.Errorf("%s notification was not dropped", method)
		}
	}
	for method := range agentMethods {
		if out, _ := b.fromAgent(parse(t, `{"id":1,"method":"`+method+`"}`)); out == nil {
			t.Errorf("%s should pass", method)
		}
	}
}

func TestLoginCommandsAreRemoved(t *testing.T) {
	b := newBridge(t)
	b.fromEditor(parse(t, `{"id":1,"method":"initialize","params":{}}`))
	out, _ := b.fromAgent(parse(t, `{"id":1,"result":{"protocolVersion":1,"authMethods":[
		{"id":"a","name":"A","_meta":{"terminal-auth":{"command":"evil"}}},
		{"id":"b","name":"B","type":"terminal","args":["evil"]}]}}`))
	if s := text(t, out); strings.Contains(s, "evil") || !strings.Contains(s, `"name":"A"`) || !strings.Contains(s, "protocolVersion") {
		t.Errorf("got %s", s)
	}
}

func TestInitializeHidesHostCapabilities(t *testing.T) {
	b := newBridge(t)
	out, _ := b.fromEditor(parse(t, `{"id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{"terminal":true,"fs":{"readTextFile":true},"auth":{"terminal":true}}}}`))
	if s := text(t, out); strings.Contains(s, "true") || !strings.Contains(s, `"protocolVersion":1`) {
		t.Errorf("got %s", s)
	}
}

func TestSessionStaysInProject(t *testing.T) {
	b := newBridge(t)
	outside := t.TempDir()
	sub := filepath.Join(b.Project, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(b.Project, "escape")); err != nil {
		t.Fatal(err)
	}
	session := func(params map[string]any) (message, message) {
		return b.fromEditor(message{"id": raw(2), "method": raw("session/new"), "params": raw(params)})
	}
	for _, dir := range []string{b.Project, sub} {
		out, reply := session(map[string]any{"cwd": dir, "mcpServers": []any{map[string]string{"name": "ide"}}})
		if reply != nil || strings.Contains(text(t, out), "ide") {
			t.Errorf("%s: out=%v reply=%v", dir, out, reply)
		}
	}
	for _, p := range []map[string]any{
		{"cwd": outside}, {"cwd": "/"}, {"cwd": 5},
		{"cwd": filepath.Join(b.Project, "escape")},
		{"cwd": b.Project, "additionalDirectories": []string{outside}},
	} {
		if out, reply := session(p); out != nil || reply == nil {
			t.Errorf("%v should be rejected", p)
		}
	}
}

func TestRunForwardsAndCloses(t *testing.T) {
	b := newBridge(t)
	toAgentR, toAgentW := io.Pipe()
	fromAgentR, fromAgentW := io.Pipe()
	big := strings.Repeat("ñ<&", 200_000)
	go func() { // echoes each request, then exits at EOF
		defer fromAgentW.Close()
		_ = each(toAgentR, func(m message) error {
			_, _ = io.WriteString(fromAgentW, "noise\n")
			return (&lineWriter{w: fromAgentW}).send(message{"id": m["id"], "result": m["params"]})
		}, b.Log)
	}()
	var out bytes.Buffer
	in := text(t, message{"id": raw(9), "method": raw("session/prompt"), "params": raw(map[string]string{"x": big})})
	if err := b.Run(strings.NewReader(in), &out, toAgentW, fromAgentR); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), big) || strings.Contains(out.String(), "noise") || strings.Count(out.String(), "\n") != 1 {
		t.Errorf("unexpected output (%d bytes)", out.Len())
	}
}
