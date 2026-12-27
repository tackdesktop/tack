package teams

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Important and urgent messages go out marked, and show it when they come.
func TestImportantMessages(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	dm, _ := b.idOf(chatID)
	general, _ := b.idOf(generalConv)
	if r := call("commands.list"); fmt.Sprint(r["commands"]) == "map[]" {
		t.Fatalf("no commands: %v", r)
	}
	p.set("POST conversations/"+chatID+"/messages", `{"OriginalArrivalTime":1700000009000}`)
	p.set("conversations/"+chatID+"/messages", `{"messages":[{"id":"1700000009000","messagetype":"RichText/Html","content":"<p>corre</p>","from":"8:orgid:me","properties":{"importance":"urgent"}}]}`)
	if r := call("chat.command", "command", "/urgent", "channel", dm, "text", "corre"); r["ok"] != true {
		t.Fatal(r)
	}
	p.mu.Lock()
	sent := ""
	for i, a := range p.asked {
		if strings.HasPrefix(a, "POST ") && strings.HasSuffix(a, chatID+"/messages") {
			sent = p.sent[i]
		}
	}
	p.mu.Unlock()
	if !strings.Contains(sent, `"importance":"urgent"`) || !strings.Contains(sent, "corre") {
		t.Errorf("sent %s", sent)
	}
	ts, _ := slackTS("1700000009000")
	for end := time.Now().Add(5 * time.Second); !b.Session().World.Has(dm, ts); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("it doesn't show")
		}
	}
	m, _ := b.Session().World.Message(dm, ts)
	if len(m.Attachments) != 1 || !strings.Contains(m.Attachments[0].Text, "Urgente") {
		t.Errorf("shown with %+v", m.Attachments)
	}
	for _, c := range [][]string{{"command", "/urgent", "channel", general, "text", "x"}, {"command", "/important", "channel", dm}, {"command", "/nada", "channel", dm, "text", "x"}} {
		if r := call("chat.command", c...); r["ok"] == true {
			t.Errorf("%v: accepted", c)
		}
	}
}

// Who read a message is told to the viewer alone.
func TestSeenBy(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	dm, _ := b.idOf(chatID)
	if _, err := b.load(dm, false); err != nil {
		t.Fatal(err)
	}
	list, _ := json.Marshal(call("apps.actions.v2.list"))
	if !strings.Contains(string(list), actSeen) || !strings.Contains(string(list), "message_action") {
		t.Fatalf("shortcuts: %s", list)
	}
	ts, _ := slackTS("1700000001000") // the viewer's own
	horizon := func(until string) {
		p.set("/threads/"+chatID+"/consumptionhorizons", `{"consumptionhorizons":[{"id":"8:orgid:me","consumptionhorizon":"1700000002000;1;0"},{"id":"8:orgid:ana","consumptionhorizon":"`+until+`;1;0"},{"id":"28:bot"}]}`)
	}
	horizon("1700000000500")
	if s, err := b.seenBy(dm, ts); err != nil || !strings.Contains(s, "Ninguém leu ainda") {
		t.Errorf("unread: %q, %v", s, err)
	}
	horizon("1700000001500")
	if s, err := b.seenBy(dm, ts); err != nil || !strings.Contains(s, "Visto por") || strings.Count(s, "<@") != 1 {
		t.Errorf("read: %q, %v", s, err)
	}
	r := call("apps.actions.v2.execute", "action_id", actSeen, "app_id", "A0TACKACTS", "context", `{"channel_id":"`+dm+`","message_ts":"`+ts+`"}`)
	if r["ok"] != true || p.count("PUT ")+p.count("POST conv") != 0 {
		t.Errorf("run: %v", r)
	}
	general, _ := b.idOf(generalConv)
	if _, err := b.load(general, false); err != nil {
		t.Log(err)
	}
	if got := seenText(nil, []string{"a"}); !strings.Contains(got, "Ninguém") {
		t.Error(got)
	}
	many := make([]string, 45)
	for i := range many {
		many[i] = fmt.Sprintf("<@U%02d>", i)
	}
	if got := seenText(many, nil); !strings.HasSuffix(got, "e mais 15") {
		t.Errorf("45 people: %q", got)
	}
}
