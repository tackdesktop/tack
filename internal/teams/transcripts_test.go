package teams

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/slack"
)

// fakeListener is a transcriber that hears the same call every time.
func fakeListener(t *testing.T) string {
	p := filepath.Join(t.TempDir(), "listen")
	err := os.WriteFile(p, []byte(`#!/bin/sh
echo '{"state":"ready"}'
echo '{"ch":0,"text":"bom"}'
echo '{"ch":0,"text":"Bom dia.","final":true}'
echo '{"ch":1,"text":"Bom dia, o prazo é sexta.","final":true}'
echo '{"ch":1,"text":"Eu aviso o time.","final":true}'
cat >/dev/null
echo '{"ch":0,"text":"Combinado <fim>.","final":true}'
`), 0o700)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func aDM(t *testing.T, b *Bridge) string {
	for _, s := range b.sess.World.Summaries() {
		if _, ok := b.convOf(s.ID); ok && strings.HasPrefix(s.ID, "D") {
			return s.ID
		}
	}
	t.Fatal("no direct conversation")
	return ""
}

func hearCall(t *testing.T, b *Bridge, ch string) []huddle.Heard {
	heard := make(chan huddle.Heard, 20)
	l, err := b.Hear(ch, func(h huddle.Heard) string { heard <- h; return h.User })
	if err != nil {
		t.Fatal(err)
	}
	var out []huddle.Heard
	for range 4 {
		out = append(out, <-heard)
	}
	if text, err := b.readCall(""); err != nil || !strings.Contains(text, "acontecendo agora") || !strings.Contains(text, "o prazo é sexta. Eu aviso o time.") {
		t.Errorf("during the call: %q %v", text, err)
	}
	l.Close()
	return out
}

func cardsOf(b *Bridge) (cards, texts []slack.Message) {
	for _, m := range b.sess.World.Latest(callsConv, 50) {
		if m.ThreadTS == "" || m.ThreadTS == m.TS {
			cards = append(cards, m)
			if thread := b.sess.World.ThreadOf(callsConv, m.TS); len(thread) > 1 { // it may be deleted by now
				texts = append(texts, thread[1:]...)
			}
		}
	}
	return
}

func TestCallTranscript(t *testing.T) {
	b, p, call := serveRemote(t)
	b.ListenPath = fakeListener(t)
	dir, key := filepath.Join(t.TempDir(), "calls"), bytes.Repeat([]byte{7}, 32)
	if err := b.KeepCalls(dir, key); err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	before := len(p.asked)
	p.mu.Unlock()
	ch := aDM(t, b)
	got := hearCall(t, b, ch)
	if got[0].User != demo.SelfID || !got[0].Partial || got[1].Partial || got[0].ID != got[1].ID || got[2].User == demo.SelfID || got[2].User == othersUser || got[2].ID == got[3].ID {
		t.Errorf("%+v", got)
	}
	cards, texts := cardsOf(b)
	if len(cards) != 1 || len(texts) != 1 || !strings.Contains(string(cards[0].Blocks), callSum) {
		t.Fatalf("%d cards, %d texts", len(cards), len(texts))
	}
	if s := texts[0].Text; !strings.Contains(s, "Bom dia, o prazo é sexta. Eu aviso o time.") || !strings.Contains(s, "Combinado &lt;fim&gt;.") || strings.Count(s, "\n") != 2 {
		t.Errorf("%q", s)
	}
	p.mu.Lock()
	if len(p.asked) != before {
		t.Errorf("Teams was asked: %q", p.asked[before:])
	}
	p.mu.Unlock()

	// off and on again in the same call: still one transcript
	hearCall(t, b, ch)
	if cards, _ = cardsOf(b); len(cards) != 1 || len(b.records.all) != 1 || len(b.records.all[0].Lines) != 8 {
		t.Fatalf("%d cards, %d calls", len(cards), len(b.records.all))
	}
	id := b.records.all[0].ID

	// on the disk it is unreadable, and another start shows it
	files, _ := os.ReadDir(dir)
	if len(files) != 1 {
		t.Fatal(files)
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, files[0].Name())); len(raw) == 0 || bytes.Contains(raw, []byte("prazo")) {
		t.Error("the transcript is in the clear")
	}
	again, _, _ := serveRemote(t)
	if err := again.KeepCalls(dir, key); err != nil {
		t.Fatal(err)
	}
	if cards, texts := cardsOf(again); len(cards) != 1 || len(texts) != 1 {
		t.Errorf("after a restart: %d cards, %d texts", len(cards), len(texts))
	}
	for _, s := range again.sess.World.Summaries() {
		if s.ID == callsConv && s.Unread {
			t.Error("an old transcript came as news")
		}
	}

	b.records.dir = t.TempDir()
	press := func(action string) {
		if r := call("blocks.actions", "actions", `[{"action_id":"`+action+`","value":"`+id+`"}]`, "container", `{"channel_id":"`+callsConv+`","message_ts":"`+cards[0].TS+`"}`); r["ok"] != true {
			t.Fatal(action, r)
		}
	}
	press(callSave)
	press(callSave) // over nothing
	eventually(t, "not saved twice", func() bool { f, _ := os.ReadDir(b.records.dir); return len(f) == 2 })
	press(callDrop)
	eventually(t, "not deleted", func() bool { c, _ := cardsOf(b); return len(c) == 0 })
	b.callSay(id, "tarde")
	if c, _ := cardsOf(b); len(c) != 0 {
		t.Error("an answer to a deleted transcript is left alone in the conversation")
	}
	eventually(t, "still on the disk", func() bool { f, _ := os.ReadDir(dir); return len(f) == 0 })
	if _, err := b.readCall(id); err == nil {
		t.Error("an agent still reads it")
	}
}

func TestCallTranscriptFails(t *testing.T) {
	b, _, _ := serveRemote(t)
	b.ListenPath = filepath.Join(t.TempDir(), "old")
	if err := os.WriteFile(b.ListenPath, []byte("#!/bin/sh\necho '{\"error\":\"system\"}'\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Hear(aDM(t, b), nil); err == nil || !strings.Contains(err.Error(), "macOS 26") {
		t.Error(err)
	}
	if len(b.records.all) != 0 {
		t.Error("an empty transcript stayed")
	}
}

func TestPieces(t *testing.T) {
	s := strings.Repeat("ação ", 100) + strings.Repeat("é", 100)
	var n int
	for _, p := range pieces(s, 64) {
		if len(p) > 64 || !strings.HasPrefix(s, "a") || strings.ContainsRune(p, '\uFFFD') || strings.ToValidUTF8(p, "?") != p {
			t.Errorf("%q", p)
		}
		n += len(strings.ReplaceAll(p, " ", ""))
	}
	if n != len(strings.ReplaceAll(s, " ", "")) {
		t.Error("text was lost")
	}
}

func TestClaudeSwitch(t *testing.T) {
	b, _, _ := serveRemote(t)
	if err := b.SetClaude(false); err != nil || b.ClaudeConv() != "" {
		t.Fatal(err)
	}
	if err := b.SetClaude(true); err == nil {
		t.Error("on without a folder")
	}
	b.AgentDir = t.TempDir()
	cmd, err := b.ServeAgents(true)
	if err != nil || !strings.Contains(cmd, "http://127.0.0.1:") || !strings.Contains(cmd, "Bearer ") {
		t.Fatal(cmd, err)
	}
	if on, server := b.Claude(); !on || !server || b.ClaudeConv() != agentConv {
		t.Error(on, server)
	}
	if b.sess.World.Pref(claudePref) != true {
		t.Error("not remembered")
	}
	if err := b.SetClaude(false); err != nil {
		t.Fatal(err)
	}
	if on, server := b.Claude(); on || server {
		t.Error("still on")
	}
}

func TestCallTranscriptOfAGroup(t *testing.T) {
	b, _, _ := serveRemote(t)
	b.ListenPath = fakeListener(t)
	general, _ := b.idOf(generalConv)
	ana := b.userID("8:orgid:ana")
	done := make(chan bool, 20)
	l, err := b.Hear(general, func(h huddle.Heard) string {
		defer func() { done <- true }()
		if h.User == "" && strings.Contains(h.Text, "sexta") {
			return ana // the session heard her in the mix
		}
		if h.User == "" {
			return h.Else
		}
		return h.User
	})
	if err != nil {
		t.Fatal(err)
	}
	for range 4 {
		<-done
	}
	l.Close()
	got := strings.Join(b.records.all[0].text(""), "\n")
	if !strings.Contains(got, b.nameOf(ana)+" (") || !strings.Contains(got, "Outros (") {
		t.Error(got)
	}
}
