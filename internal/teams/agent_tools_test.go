package teams

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/some-du6e/clack/internal/slack"
)

func TestAgentToolsAsk(t *testing.T) {
	b, _, call := serveRemote(t)
	if err := b.Agent(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	s, err := b.serveMCP("127.0.0.1:0", "secret")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rpc := func(method, params string) string {
		r, _ := http.NewRequest(http.MethodPost, s.url(), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":`+params+`}`))
		r.Header.Set("Authorization", "Bearer secret")
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			return err.Error()
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		return string(raw)
	}
	use := `{"name":"approve","arguments":{"tool_name":"mcp__tickets__create","input":{"title":"<@U1> *x*"},"tool_use_id":"t"}}`
	if r := rpc("tools/list", "{}"); strings.Contains(r, `"approve"`) {
		t.Error("other agents see the question tool")
	}
	if r := rpc("tools/call", use); !strings.Contains(r, `"isError":true`) {
		t.Errorf("another agent asked: %s", r)
	}
	s.asks = true
	last := func() slack.Message { return b.sess.World.Latest(agentConv, 1)[0] }
	answer := func(action string) string {
		done := make(chan string, 1)
		n := len(b.sess.World.Latest(agentConv, 50))
		go func() { done <- rpc("tools/call", use) }()
		eventually(t, "no question", func() bool { return len(b.sess.World.Latest(agentConv, 50)) == n+1 })
		m := last()
		if !strings.Contains(string(m.Blocks), "create") || !bytes.Contains(m.Blocks, []byte(`"plain_text"`)) {
			t.Errorf("%s", m.Blocks)
		}
		b.agent.mu.Lock()
		id := ""
		for k := range b.agent.asks {
			id = k
		}
		b.agent.mu.Unlock()
		call("blocks.actions", "actions", `[{"action_id":"`+action+`","value":"`+id+`"}]`, "container", `{"channel_id":"`+agentConv+`","message_ts":"`+m.TS+`"}`)
		return <-done
	}
	if r := answer(askNo); !strings.Contains(r, `\"deny\"`) {
		t.Error(r)
	}
	if r := answer(askYes); !strings.Contains(r, `\"allow\"`) || !strings.Contains(r, `updatedInput`) {
		t.Error(r)
	}
	if strings.Contains(string(last().Blocks), askYes) {
		t.Error("the buttons stayed")
	}
	if r := answer(askAlways); !strings.Contains(r, `\"allow\"`) {
		t.Error(r)
	}
	if r := rpc("tools/call", use); !strings.Contains(r, `\"allow\"`) { // no question any more
		t.Error(r)
	}
	b.hear("nova")
	if r := answer(askNo); !strings.Contains(r, `\"deny\"`) {
		t.Error("a new conversation kept the permission")
	}
	if r := b.approve(t.Context(), json.RawMessage(`{"tool_name":"mcp__x__y","input":{"a":"`+strings.Repeat("a", askChunk*askBlocksMost+1)+`"}}`)); !strings.Contains(r, "deny") {
		t.Error("something nobody can read was let through")
	}
}

func TestAgentServers(t *testing.T) {
	home := t.TempDir()
	defer func(was string) { claudeHome = was }(claudeHome)
	claudeHome = home
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"mcpServers":{"tickets":{"type":"http","url":"https://t.example/mcp?key=SECRET","headers":{"A":"SECRET"}},"docs":{"command":"/bin/docs-mcp","env":{"K":"SECRET"}},"tack":{"url":"http://127.0.0.1"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	b, _, _ := serveRemote(t)
	if err := b.Agent(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	s, err := b.serveMCP("127.0.0.1:0", "x")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if conf, asks, _ := b.agentServers(s); asks || bytes.Contains(conf, []byte("SECRET")) {
		t.Errorf("servers nobody chose: %s", conf)
	}
	if err := b.SetAgentServer("tickets", true); err != nil {
		t.Fatal(err)
	}
	got := b.AgentServers()
	if len(got) != 2 || got[0] != (AgentServer{"docs", "docs-mcp", false}) || got[1] != (AgentServer{"tickets", "t.example", true}) {
		t.Errorf("%+v", got)
	}
	conf, asks, _ := b.agentServers(s)
	if !asks || !bytes.Contains(conf, []byte("t.example")) || bytes.Contains(conf, []byte("docs-mcp")) {
		t.Errorf("%s", conf)
	}
	if raw, _ := os.ReadFile(filepath.Join(b.agent.dir, "agent.json")); !bytes.Contains(raw, []byte("tickets")) || bytes.Contains(raw, []byte("SECRET")) {
		t.Errorf("kept: %s", raw)
	}
}
