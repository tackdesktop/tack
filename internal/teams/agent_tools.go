package teams

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/slack"
)

// Claude can use the MCP servers the viewer has in Claude Code, those chosen
// in Preferences. What it reads in a conversation may try to steer it, so each
// use of theirs waits for the viewer, who sees exactly what would be sent.

const (
	askTool   = "approve" // of this answer's own server (mcp.go)
	askYes    = "tack_ask_yes"
	askAlways = "tack_ask_always"
	askNo     = "tack_ask_no"

	askChunk      = 2800 // of a block's text
	askBlocksMost = 10   // blocks: what can't be shown whole can't be allowed
)

// AgentServer is an MCP server of the viewer's Claude Code.
type AgentServer struct {
	Name  string
	Where string // its address or program, without what may be secret
	On    bool
}

// ask is a use of a tool waiting for the viewer.
type ask struct {
	tool   string
	blocks []any
	answer chan bool
}

// claudeHome is where Claude Code keeps its settings, when not in the usual
// place.
var claudeHome = os.Getenv("CLAUDE_CONFIG_DIR")

// claudeServers are the servers Claude Code has for the viewer everywhere.
func claudeServers() map[string]json.RawMessage {
	path := filepath.Join(claudeHome, ".claude.json")
	if claudeHome == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		path = filepath.Join(home, ".claude.json")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var c struct {
		Servers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		log.Printf("teams: servidores MCP do Claude Code: %v", err)
		return nil
	}
	delete(c.Servers, "tack") // this app itself
	return c.Servers
}

// AgentServers lists them for Preferences.
func (b *Bridge) AgentServers() []AgentServer {
	b.agent.mu.Lock()
	on := slices.Clone(b.agent.set.Servers)
	b.agent.mu.Unlock()
	var out []AgentServer
	for name, raw := range claudeServers() {
		var s struct{ URL, Command string }
		_ = json.Unmarshal(raw, &s)
		where := filepath.Base(s.Command)
		if s.URL != "" {
			where = ""
			if u, err := url.Parse(s.URL); err == nil {
				where = u.Host
			}
		}
		out = append(out, AgentServer{Name: name, Where: where, On: slices.Contains(on, name)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// SetAgentServer lets Claude use one of them, or no longer.
func (b *Bridge) SetAgentServer(name string, on bool) error {
	a := &b.agent
	a.mu.Lock()
	defer a.mu.Unlock()
	a.set.Servers = slices.DeleteFunc(a.set.Servers, func(s string) bool { return s == name })
	if on {
		a.set.Servers = append(a.set.Servers, name)
	}
	return a.keep()
}

// keep writes the settings: called with mu held.
func (a *agent) keep() error {
	if a.dir == "" { // never turned on
		return nil
	}
	raw, err := json.Marshal(a.set)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(a.dir, "agent.json"), raw, 0o600)
}

// agentServers is the configuration of one run: this app's server and the
// chosen ones. asks is whether any of those are there.
func (b *Bridge) agentServers(s *mcpServer) (conf []byte, asks bool, err error) {
	b.agent.mu.Lock()
	on := slices.Clone(b.agent.set.Servers)
	b.agent.mu.Unlock()
	// the timeout is for the viewer's answer, not for ours
	servers := obj{"tack": obj{"type": "http", "url": s.url(), "headers": obj{"Authorization": "Bearer " + s.token}, "timeout": askWait.Milliseconds()}}
	for name, raw := range claudeServers() {
		if slices.Contains(on, name) {
			servers[name], asks = raw, true
		}
	}
	conf, err = json.Marshal(obj{"mcpServers": servers})
	return conf, asks, err
}

const askWait = 30 * time.Minute

// approve is Claude Code asking whether a tool may be used. It answers when
// the viewer does.
func (b *Bridge) approve(ctx context.Context, raw json.RawMessage) string {
	var q struct {
		Tool  string          `json:"tool_name"`
		Input json.RawMessage `json:"input"`
	}
	no := func(why string) string {
		out, _ := json.Marshal(obj{"behavior": "deny", "message": why})
		return string(out)
	}
	if json.Unmarshal(raw, &q) != nil || !strings.HasPrefix(q.Tool, "mcp__") {
		return no("Ferramenta desconhecida.")
	}
	if len(q.Input) == 0 {
		q.Input = json.RawMessage("{}")
	}
	yes, _ := json.Marshal(obj{"behavior": "allow", "updatedInput": q.Input})
	a := &b.agent
	a.mu.Lock()
	always := a.always[q.Tool]
	a.mu.Unlock()
	if always {
		return string(yes)
	}
	blocks, ok := askBlocks(q.Tool, q.Input)
	if !ok {
		return no("Os dados são grandes demais para a pessoa conferir. Divida em partes menores.")
	}
	k := &ask{tool: q.Tool, blocks: blocks, answer: make(chan bool, 1)}
	id := newToken()[:12]
	a.mu.Lock()
	if a.asks == nil {
		a.asks = map[string]*ask{}
	}
	a.asks[id] = k
	if a.clock != nil { // the viewer's time isn't Claude's
		a.clock.Stop()
	}
	a.mu.Unlock()
	b.agentStatus(say("is waiting for your answer…", "está esperando a sua resposta…"))
	button := func(action, text, style string) obj {
		o := obj{"type": "button", "action_id": action, "value": id, "text": obj{"type": "plain_text", "text": text}}
		if style != "" {
			o["style"] = style
		}
		return o
	}
	ts := b.say(say("Claude wants to use a tool", "O Claude quer usar uma ferramenta"), append(slices.Clone(blocks), obj{"type": "actions", "block_id": "q" + id, "elements": []any{
		button(askYes, say("Allow once", "Permitir uma vez"), "primary"), button(askAlways, say("Allow in this conversation", "Permitir nesta conversa"), ""), button(askNo, say("Don’t allow", "Não permitir"), "")}}))
	defer func() {
		a.mu.Lock()
		delete(a.asks, id)
		if a.clock != nil {
			a.clock.Reset(agentTime)
		}
		a.mu.Unlock()
	}()
	wait := time.NewTimer(askWait - time.Minute)
	defer wait.Stop()
	select {
	case ok := <-k.answer:
		b.agentStatus(say("is thinking…", "está pensando…"))
		if ok {
			return string(yes)
		}
		return no("A pessoa não permitiu. Não tente de novo nem por outro caminho: diga o que ficou sem fazer.")
	case <-ctx.Done():
	case <-wait.C:
	case <-b.ctx.Done():
	}
	b.askDone(ts, k, say("No answer", "Sem resposta"))
	return no("A pessoa não respondeu.")
}

// askBlocks shows a use of a tool whole. ok is false when it doesn't fit.
func askBlocks(tool string, input json.RawMessage) (blocks []any, ok bool) {
	server, name, _ := strings.Cut(strings.TrimPrefix(tool, "mcp__"), "__")
	blocks = []any{section(say("Claude wants to use *", "O Claude quer usar *") + slackText(name) + say("* of *", "* de *") + slackText(server) + say("*, with:", "*, com:"))}
	var v any
	text := string(input)
	if json.Unmarshal(input, &v) == nil {
		if m, is := v.(map[string]any); is && len(m) == 0 {
			text = say("(nothing)", "(nada)")
		} else {
			var t strings.Builder
			e := json.NewEncoder(&t)
			e.SetEscapeHTML(false)
			e.SetIndent("", "  ")
			_ = e.Encode(v)
			text = strings.TrimSpace(t.String())
		}
	}
	parts := pieces(text, askChunk)
	if len(parts) > askBlocksMost {
		return nil, false
	}
	for _, p := range parts {
		blocks = append(blocks, obj{"type": "section", "text": obj{"type": "plain_text", "text": p}})
	}
	return blocks, true
}

func (b *Bridge) askDone(ts string, k *ask, note string) {
	raw, _ := json.Marshal(append(slices.Clone(k.blocks), obj{"type": "context", "elements": []any{obj{"type": "mrkdwn", "text": note}}}))
	b.sess.World.Change(agentConv, ts, func(m *slack.Message) { m.Blocks = raw })
}

// asked is the viewer's answer to one.
func (b *Bridge) askAnswered(ts, action, id string) {
	a := &b.agent
	a.mu.Lock()
	k := a.asks[id]
	delete(a.asks, id)
	if k != nil && action == askAlways {
		if a.always == nil {
			a.always = map[string]bool{}
		}
		a.always[k.tool] = true
	}
	a.mu.Unlock()
	if k == nil {
		return
	}
	note := map[string]string{askYes: say("Allowed once", "Permitido uma vez"), askAlways: say("Allowed in this conversation", "Permitido nesta conversa")}[action]
	b.askDone(ts, k, orDefault(note, say("Not allowed", "Não permitido")))
	k.answer <- action != askNo
}

var errSlow = errors.New("took too long")
