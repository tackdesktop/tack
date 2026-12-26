package teams

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestMCP(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	if err := b.Agent(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	s, err := b.serveMCP("127.0.0.1:0", "segredo")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	post := func(token, origin, method string, params any) (int, map[string]any) {
		raw, _ := json.Marshal(obj{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		req, _ := http.NewRequest("POST", s.url(), bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+token)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var m map[string]any
		_ = json.NewDecoder(res.Body).Decode(&m)
		return res.StatusCode, m
	}
	if code, _ := post("errado", "", "tools/list", nil); code != 401 {
		t.Errorf("wrong token: %d", code)
	}
	if code, _ := post("segredo", "https://evil.example", "tools/list", nil); code != 403 {
		t.Errorf("a web page: %d", code)
	}
	if _, m := post("segredo", "", "initialize", obj{"protocolVersion": "2025-06-18"}); m["result"] == nil {
		t.Errorf("%v", m)
	}
	tool := func(name string, args obj) string {
		_, m := post("segredo", "", "tools/call", obj{"name": name, "arguments": args})
		raw, _ := json.Marshal(m["result"])
		return string(raw)
	}
	dm := b.byConv[chatID]
	if r := tool("list_conversations", obj{}); !strings.Contains(r, dm) || strings.Contains(r, agentConv) {
		t.Error(r)
	}
	if r := tool("read_conversation", obj{"conversation": dm}); !strings.Contains(r, "oi") {
		t.Error(r)
	}
	if r := tool("read_conversation", obj{"conversation": "C0NADA"}); !strings.Contains(r, `"isError":true`) {
		t.Error(r)
	}
	sent := func() (n int) {
		p.mu.Lock()
		defer p.mu.Unlock()
		for _, a := range p.asked {
			if strings.HasPrefix(a, "POST ") && strings.HasSuffix(a, chatID+"/messages") {
				n++
			}
		}
		return n
	}
	p.mu.Lock()
	p.answer["POST "+chatID+"/messages"] = `{"OriginalArrivalTime":1700000200000}`
	p.mu.Unlock()
	if r := tool("propose_message", obj{"conversation": dm, "text": "combinado <!channel>"}); strings.Contains(r, `"isError":true`) {
		t.Fatal(r)
	}
	if sent() != 0 {
		t.Fatal("a proposal was sent without the viewer")
	}
	b.agent.mu.Lock()
	var id string
	for id = range b.agent.drafts {
	}
	b.agent.mu.Unlock()
	card := b.sess.World.Latest(agentConv, 1)[0]
	click := func() {
		call("blocks.actions", "actions", `[{"action_id":"tack_send","value":"`+id+`"}]`, "container", `{"channel_id":"`+agentConv+`","message_ts":"`+card.TS+`"}`)
	}
	click()
	click()
	eventually(t, "the click sent nothing", func() bool {
		m, _ := b.sess.World.Message(agentConv, card.TS)
		return strings.Contains(string(m.Blocks), "Enviada")
	})
	if n := sent(); n != 1 {
		t.Errorf("sent %d times", n)
	}
}

func TestClaudeConversationStaysHere(t *testing.T) {
	b, p, call := serveRemote(t) // read-only, and still allowed here
	if err := b.Agent(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	before := len(p.asked)
	p.mu.Unlock()
	if r := call("chat.postMessage", "channel", agentConv, "text", "ajuda"); r["ok"] != true {
		t.Fatal(r)
	}
	eventually(t, "no answer", func() bool {
		ms := b.sess.World.Latest(agentConv, 5)
		return len(ms) == 2 && ms[1].User == agentUser
	})
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.asked) != before {
		t.Errorf("Teams was asked: %q", p.asked[before:])
	}
}

func TestFollowClaude(t *testing.T) {
	b, _, _ := serveRemote(t)
	out := `{"type":"system","subtype":"init","session_id":"s1"}
{"type":"stream_event","event":{"type":"content_block_start","content_block":{"type":"text"}}}
{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"## Resumo\n- **Ana** disse <@U1>"}}}
{"type":"stream_event","event":{"type":"content_block_start","content_block":{"type":"tool_use","name":"mcp__tack__read_conversation"}}}
{"type":"stream_event","event":{"type":"content_block_start","content_block":{"type":"text"}}}
{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"fim"}}}
{"type":"result","is_error":false,"result":"fim","session_id":"s1"}
`
	s, err := b.follow(strings.NewReader(out))
	if s != "s1" || err != nil {
		t.Fatal(s, err)
	}
	ms := b.sess.World.Latest(agentConv, 5)
	if len(ms) != 2 || ms[0].Text != "*Resumo*\n• *Ana* disse &lt;@U1&gt;" || ms[1].Text != "fim" || ms[1].StreamingState != "completed" {
		t.Errorf("%+v", ms)
	}
	if _, err := b.follow(strings.NewReader(`{"type":"result","is_error":true,"result":"sem login"}`)); err == nil || err.Error() != "sem login" {
		t.Error(err)
	}
}
