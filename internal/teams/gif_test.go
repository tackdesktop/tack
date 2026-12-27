package teams

import (
	"strings"
	"testing"

	"github.com/some-du6e/clack/internal/slack"
)

func TestGiphy(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	dm, _ := b.idOf(chatID)
	const search = "POST inputextension.giphy/execute"
	one := func(id, w, h string) string {
		return `{"composeValue":"https://media0.giphy.com/media/` + id + `/giphy.gif","fieldValues":[{"fieldName":"title","fieldValue":"Festa \"boa\" <b>"},{"fieldName":"width","fieldValue":"` + w + `"},{"fieldName":"height","fieldValue":` + h + `},
			{"fieldName":"previewImageFW","fieldValue":"https://media0.giphy.com/media/` + id + `/200w.gif"}]}`
	}
	p.set(search, `{"result":[{"result":[`+one("a", "500", "500")+`,{"composeValue":"https://evil.example/x.gif","fieldValues":[{"fieldName":"width","fieldValue":"1"},{"fieldName":"height","fieldValue":"1"}]},`+one("b", "100", "80")+`]}]}`)
	if r := call("chat.command", "command", gifCommand, "channel", dm, "text", " festa  boa "); r["ok"] != true {
		t.Fatal(r)
	}
	offer := func() *gifOffer {
		b.mu.Lock()
		defer b.mu.Unlock()
		if len(b.offers) == 0 {
			return nil
		}
		o := *b.offers[0]
		return &o
	}
	o := offer()
	if o == nil || o.words != "festa boa" || len(o.list) != 2 || o.ts == "" || o.list[0].h != gifHeight || o.list[0].w != gifHeight {
		t.Fatalf("%+v", o)
	}
	click := func(action string) {
		t.Helper()
		if r := call("blocks.actions", "actions", `[{"action_id":"`+action+`","value":"`+o.id+`"}]`, "container", `{"channel_id":"`+dm+`","message_ts":"`+o.ts+`"}`); r["ok"] != true {
			t.Fatal(r)
		}
	}
	click(gifNext)
	eventually(t, "the next GIF never came", func() bool { n := offer(); return n != nil && n.at == 1 && n.ts != o.ts })
	p.set("POST conversations/"+chatID+"/messages", `{"OriginalArrivalTime":1700000009000}`)
	for range 2 { // two clicks, one message
		click(gifSend)
	}
	eventually(t, "nothing was posted", func() bool { return len(posted(p)) > 0 })
	if s := posted(p); len(s) != 1 || !strings.Contains(s[0], `media/b/giphy.gif`) || !strings.Contains(s[0], "schema.skype.com/Giphy") || strings.Contains(s[0], `<b>`) {
		t.Errorf("posted %q", s)
	}

	p.set(search, `{"result":[{"result":[]}]}`)
	if err := b.giphy(dm, slack.Message{Text: "nada"}); err != nil || offer() != nil {
		t.Errorf("nothing found: %v", err)
	}
	for u, want := range map[string]bool{"https://media0.giphy.com/a.gif": true, "https://giphy.com.evil.example/a.gif": false, "http://giphy.com/a.gif": false, "https://x@giphy.com/a": false} {
		if isGiphy(u) != want {
			t.Errorf("%s: %v", u, !want)
		}
	}
	f := b.pictures("m", o.list[0].html())
	if len(f) != 1 || f[0].Filetype != "gif" || f[0].Title != `Festa "boa" <b>` {
		t.Errorf("a GIF arrived as %+v", f)
	}
}

// posted are the bodies of the messages sent to the chat.
func posted(p *fakePage) (out []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, a := range p.asked {
		if strings.HasPrefix(a, "POST ") && strings.HasSuffix(a, chatID+"/messages") {
			out = append(out, p.sent[i])
		}
	}
	return out
}
