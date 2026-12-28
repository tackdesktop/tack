package teams

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/some-du6e/clack/internal/slack"
)

func TestReplyWithQuote(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	ch := b.byConv[chatID]
	call("conversations.history", "channel", ch)
	h := b.sess.World.History(ch)
	if len(h) == 0 {
		t.Fatal("an empty chat")
	}
	first := h[0]
	said := json.RawMessage(`[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"Combinado."}]}]}]`)
	blocks := slack.WithQuote(slack.QuoteBlock(first.TS, "Outra pessoa", "outro texto"), said)

	p.set("POST conversations/"+chatID+"/messages", `{"OriginalArrivalTime":1700000020000}`)
	r := call("chat.postMessage", "channel", ch, "blocks", string(blocks), "text", "Combinado.")
	if r["ok"] != true {
		t.Fatal(r)
	}
	p.mu.Lock()
	var sent string
	for i, a := range p.asked {
		if strings.HasPrefix(a, "POST ") && strings.HasSuffix(a, "/messages") {
			var o struct{ Content string }
			_ = json.Unmarshal([]byte(p.sent[i]), &o)
			sent = o.Content
		}
	}
	p.mu.Unlock()
	u, _ := b.person(first.User)
	quote, rest, ok := strings.Cut(sent, "</blockquote>")
	if !ok || !strings.Contains(quote, `itemtype="`+replyType+`" itemid="`+teamsID(first.TS)+`"`) || !strings.Contains(quote, u.Name) || strings.Contains(sent, "Outra pessoa") || strings.Contains(sent, "outro texto") {
		t.Errorf("the quote: %s", sent)
	}
	if !strings.Contains(rest, "Combinado.") || strings.Count(sent, "<blockquote") != 1 {
		t.Errorf("the message: %s", sent)
	}
	m, _ := b.sess.World.Message(ch, r["ts"].(string))
	if m.ThreadTS != "" || !strings.Contains(string(m.Blocks), "rich_text_quote") || !strings.Contains(string(m.Blocks), "Combinado.") || !strings.Contains(string(m.Blocks), u.Name) {
		t.Errorf("shown as %+v %s", m.ThreadTS, m.Blocks)
	}

	// editing the answer keeps one quote, Teams' own
	raw, _ := json.Marshal(sent)
	p.set("conversations/"+chatID+"/messages/1700000020000", `{"id":"1700000020000","messagetype":"RichText/Html","from":"8:orgid:me","content":`+string(raw)+`}`)
	p.set("PUT conversations/"+chatID+"/messages/1700000020000", "null")
	shown := strings.Replace(string(m.Blocks), "Combinado.", "Combinado!", 1)
	var bs []map[string]any
	_ = json.Unmarshal([]byte(shown), &bs)
	delete(bs[0], "block_id") // the box makes the blocks anew
	again, _ := json.Marshal(bs)
	if r := call("chat.update", "channel", ch, "ts", r["ts"].(string), "blocks", string(again), "text", "Combinado!"); r["ok"] != true {
		t.Fatal(r)
	}
	p.mu.Lock()
	for i, a := range p.asked {
		if strings.HasPrefix(a, "PUT ") {
			var o struct{ Content string }
			_ = json.Unmarshal([]byte(p.sent[i]), &o)
			sent = o.Content
		}
	}
	p.mu.Unlock()
	if strings.Count(sent, "<blockquote") != 1 || !strings.Contains(sent, replyType) || !strings.Contains(sent, "Combinado!") {
		t.Errorf("edited to %s", sent)
	}

	// what was quoted is gone: its words stay, as a plain quote
	content, _ := b.toTeamsIn(ch, slack.WithQuote(slack.QuoteBlock("1.000100", "Ana", "sumiu"), said), "")
	if strings.Contains(content, replyType) || !strings.Contains(content, "sumiu") || !strings.Contains(content, "Combinado.") {
		t.Errorf("a quote of nothing: %s", content)
	}
	// only a quote, for files without a text
	if content, _ := b.toTeamsIn(ch, slack.WithQuote(slack.QuoteBlock(first.TS, "", ""), nil), ""); strings.Count(content, "<") != strings.Count(b.quoted(ch, first.TS), "<") {
		t.Errorf("a quote alone: %s", content)
	}
}
