package teams

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/slack"
)

// The GIFs of Slack's picker are the ones Teams finds, and go as it has them: alone, with words,
// with a file, and at the time a message is scheduled for.
func TestGIFPicker(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	dm, _ := b.idOf(chatID)
	const search = "POST inputextension.giphy/execute"
	if on, _ := call("team.prefs.get")["prefs"].(map[string]any); on["allow_native_gif_picker"] != true {
		t.Fatalf("the picker isn't offered: %v", on)
	}
	p.set(search, `{"result":[{"result":[{"composeValue":"https://media0.giphy.com/media/a/giphy.gif","fieldValues":[{"fieldName":"title","fieldValue":"Festa"},{"fieldName":"width","fieldValue":"500"},
		{"fieldName":"height","fieldValue":"250"},{"fieldName":"previewImageFW","fieldValue":"https://media0.giphy.com/media/a/200w.gif"}]}]}]}`)
	r := call("gif.search", "query", " festa  boa ")
	raw, _ := json.Marshal(r["gifs"])
	if !strings.Contains(string(raw), `"gif":{"dims":[500,250],"url":"https://media0.giphy.com/media/a/giphy.gif"}`) || !strings.Contains(string(raw), `a/200w.gif`) {
		t.Fatalf("found %s", raw)
	}
	if asked := p.lastOf("POST", "giphy/execute"); !strings.Contains(asked, `"festa boa"`) {
		t.Errorf("asked for %s", asked)
	}
	if r := call("gif.featured"); r["ok"] != true {
		t.Errorf("the popular ones: %v", r)
	}

	gif := `[{"blocks":[{"type":"image","block_id":"g1","image_url":"https://media0.giphy.com/media/a/giphy.gif","alt_text":"Festa","image_width":500,"image_height":500,"is_animated":true}]}]`
	words := `[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"viva"}]}]}]`
	const img = `<img src="https://media0.giphy.com/media/a/giphy.gif" width="250" height="250" alt="Festa" itemtype="http://schema.skype.com/Giphy">`
	p.set("POST conversations/"+chatID+"/messages", `{"OriginalArrivalTime":1700000009000}`)
	for i, blocks := range []string{"", words} {
		r := call("chat.postMessage", "channel", dm, "blocks", blocks, "attachments", gif, "client_msg_id", "c"+strconv.Itoa(i))
		m, _ := r["message"].(map[string]any)
		raw, _ := json.Marshal(m)
		if r["ok"] != true || !strings.Contains(string(raw), `"filetype":"gif"`) || strings.Contains(string(raw), "is_animated") {
			t.Fatalf("sent, it is %s", raw)
		}
		sent := posted(p)
		if last := asHTML(sent[len(sent)-1]); !strings.Contains(last, img) || strings.Contains(last, "viva") != (i == 1) {
			t.Errorf("Teams got %s", last)
		}
	}
	p.set("POST conversations/"+chatID+"/messages", `{"OriginalArrivalTime":1700000019000}`)
	if r := call("chat.postMessage", "channel", dm, "text", "", "attachments", strings.ReplaceAll(gif, "giphy.com", "evil.example")); r["ok"] == true {
		for _, s := range posted(p) {
			if strings.Contains(s, "evil") {
				t.Errorf("a picture of anywhere went as a GIF: %s", s)
			}
		}
	}

	dest := `[{"channel_id":"` + dm + `"}]`
	d, _ := call("drafts.create", "blocks", words, "attachments", gif, "destinations", dest)["draft"].(map[string]any)
	p.set("/v1/users/ME/drafts?", `{"drafts":[]}`)
	p.set("POST /v1/users/ME/drafts", "null")
	if r := call("drafts.update", "draft_id", d["id"].(string), "blocks", words, "destinations", dest, "date_scheduled", strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)); r["ok"] != true {
		t.Fatalf("schedule: %v", r)
	}
	if sent := asHTML(p.lastOf("POST", "/v1/users/ME/drafts")); !strings.Contains(sent, img) || !strings.Contains(sent, "viva") {
		t.Errorf("scheduled as %s", sent)
	}

	p.mu.Lock()
	for k := range p.answer {
		if strings.Contains(k, "giphy/execute") {
			delete(p.answer, k)
		}
	}
	p.mu.Unlock()
	if r := call("gif.search", "query", "x"); r["ok"] == true {
		t.Errorf("Teams refused and the answer is %v", r)
	}
}

// asHTML is a body as it reads: with its marks.
func asHTML(s string) string {
	return strings.NewReplacer(`\u003c`, "<", `\u003e`, ">", `\u0026`, "&", `\"`, `"`).Replace(s)
}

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
