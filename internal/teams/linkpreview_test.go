package teams

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/slack"
)

const guide = "https://guia.example/a?b=1&c=2"

const guidePage = `{"url":"https://guia.example/outro","title":"Guia <b>","description":"Cinco passos","thumbnail":"https://guia.example/capa.png","thumbnail_meta":{"width":1200,"height":630},"favicon":"x"}`

func TestFirstLink(t *testing.T) {
	a := func(u string) string { return `<a href="` + strings.ReplaceAll(u, "&", "&amp;") + `">x</a>` }
	for content, want := range map[string]string{
		"<p>nada</p>":                          "",
		"<p>https://guia.example sem link</p>": "",
		"<p>veja " + a(guide) + " e " + a("https://b.example") + "</p>":                                            guide,
		"<blockquote>" + a("https://b.example") + "</blockquote><p>" + a(guide) + "</p>":                           guide,
		"<pre>" + a("https://b.example") + "</pre><p><code>" + a("https://b.example") + "</code></p>":              "",
		a("https://contoso.sharepoint.com/x.docx") + a("https://teams.microsoft.com/l/message/1") + a(guide):       guide,
		a("http://10.0.0.1/x") + a("http://[::1]/") + a("http://localhost:3000") + a("http://intranet/x"):          "",
		a("https://nas.local/x") + a("https://eu@guia.example/") + a("mailto:a@b.example") + a("tack://c/C1/p1"):   "",
		a("https://contoso.slack.com/archives/C1/p1700000000000000") + a("https://{{host}}.example/x"):             "",
		a("https://eu-prod.asyncgw.teams.microsoft.com/v1/objects/0-a/views/imgo") + a("https://guia.example/%zz"): "",
	} {
		if got := firstLink(content); got != want {
			t.Errorf("%s: %q, not %q", content, got, want)
		}
	}
	for _, inside := range []string{"http://127.1/x", "http://0x7f.0.0.1/", "http://0177.0.0.1/", "http://1.0x7f/", "http://10.0.0.1./", "http://192.168.0.1:8080/x", "http://nas.local./",
		"https://contoso.sharepoint.com./x", "https://teams.microsoft.com./l/x", "http://app.localhost:3000/x", "http://nas.home.arpa/", "http://git.corp/", "http://nas.home/", "http://srv.localdomain/", "http://x.intranet/", "http://x.private/"} {
		if previewed(inside) {
			t.Errorf("%s goes", inside)
		}
	}
	for _, outside := range []string{guide, "https://guia.example.:8443/x", "https://são.example/x", "https://x.рф/"} {
		if !previewed(outside) {
			t.Errorf("%s doesn't go", outside)
		}
	}
	for at, want := range map[string]bool{
		"https://br-prod.asyncgw.teams.microsoft.com/urlp/v1/url/info?url=x":    true,
		"http://br-prod.asyncgw.teams.microsoft.com/urlp/v1/url/info?url=x":     false,
		"https://br-prod.asyncgw.teams.microsoft.com/urlp/v1/url/info/../x":     false,
		"https://evil.example/urlp/v1/url/info?url=x":                           false,
		"https://a@br-prod.asyncgw.teams.microsoft.com/urlp/v1/url/info?url=x":  false,
		"https://br-prod.asyncgw.teams.microsoft.com/v1/objects/0-a/views/imgo": false,
	} {
		if got := allowedInfo(at); got != want {
			t.Errorf("%s: %v", at, got)
		}
	}
	if got := (&Remote{media: "https://br-prod.asyncgw.teams.microsoft.com/v1"}).infoAt(guide); !allowedInfo(got) || !strings.HasPrefix(got, "https://br-prod.") {
		t.Errorf("asked at %s", got)
	}
}

func linkBlocks(link string) string {
	raw, _ := json.Marshal([]obj{{"type": "rich_text", "elements": []obj{{"type": "rich_text_section", "elements": []obj{{"type": "text", "text": "veja "}, {"type": "link", "url": link}}}}}})
	return string(raw)
}

type sentLinks []struct {
	URL     string `json:"url"`
	Enabled bool   `json:"previewenabled"`
	Preview struct {
		Title, Description, PreviewURL string
		PreviewMeta                    struct{ Width, Height int }
	}
}

// lastLinks are the previews the last message sent or edited has; false for none.
func (p *fakePage) lastLinks(t *testing.T) (sentLinks, bool) {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	var body struct{ Properties map[string]any }
	for i := len(p.sent) - 1; i >= 0; i-- {
		if strings.Contains(p.sent[i], `"content"`) {
			if err := json.Unmarshal([]byte(p.sent[i]), &body); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	raw, ok := body.Properties["links"].(string)
	var out sentLinks
	if ok {
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			t.Fatalf("%v in %s", err, raw)
		}
	}
	return out, ok
}

// A message takes its link's preview with it. It goes without one when the
// service has none, or takes long, and what is being written is asked before.
func TestSendLinkPreview(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	ch := b.byConv[chatID]
	p.set("POST conversations/"+chatID+"/messages", `{"OriginalArrivalTime":1700000009000}`)
	slow, none, big := "https://devagar.example/", "https://nada.example/", "https://rascunho.example/"
	p.mu.Lock()
	p.pages = map[string]string{guide: guidePage, slow: `{"title":"Devagar"}`, big: `{"title":"Rascunho"}`}
	p.mu.Unlock()
	blocks := linkBlocks
	send := func(link string) time.Duration {
		t.Helper()
		at := time.Now()
		if r := call("chat.postMessage", "channel", ch, "text", link, "blocks", blocks(link)); r["ok"] != true {
			t.Fatalf("%s: %v", link, r)
		}
		return time.Since(at)
	}
	for range 2 {
		send(guide)
		l, _ := p.lastLinks(t)
		if len(l) != 1 || l[0].URL != guide || !l[0].Enabled || l[0].Preview.Title != "Guia <b>" || l[0].Preview.Description != "Cinco passos" ||
			l[0].Preview.PreviewURL != "https://guia.example/capa.png" || l[0].Preview.PreviewMeta.Width != 1200 || l[0].Preview.PreviewMeta.Height != 630 {
			t.Errorf("sent %+v", l)
		}
	}
	if n := p.count("INFO " + guide); n != 1 {
		t.Errorf("asked %d times", n)
	}
	send(none)
	if l, ok := p.lastLinks(t); ok {
		t.Errorf("a page that says nothing: %+v", l)
	}
	if r := call("drafts.create", "blocks", strings.Replace(blocks(big), `"url":"`+big+`"}`, `"url":"`+big+`"},{"type":"text","text":" e"}`, 1), "destinations", `[{"channel_id":"`+ch+`"}]`, "client_msg_id", "x"); r["ok"] != true {
		t.Fatal(r)
	}
	for end := time.Now().Add(5 * time.Second); p.count("INFO "+big) == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("a draft's link wasn't asked about")
		}
	}
	p.mu.Lock()
	p.about = linkWait + time.Second
	p.mu.Unlock()
	if took := send(slow); took < linkWait || took > linkWait+900*time.Millisecond {
		t.Errorf("it waited %v", took)
	}
	if l, ok := p.lastLinks(t); ok {
		t.Errorf("a late one: %+v", l)
	}
	if took := send(big); took > time.Second {
		t.Errorf("one at hand took %v", took)
	}
	if l, _ := p.lastLinks(t); len(l) != 1 || l[0].Preview.Title != "Rascunho" {
		t.Errorf("one at hand: %+v", l)
	}
}

// Editing keeps the preview while its link is there, brings that of a new link,
// and never one that was taken out.
func TestEditLinkPreview(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	ch := b.byConv[chatID]
	call("conversations.history", "channel", ch)
	const id, ts = "1700000001000", "1700000001.000000"
	const other = "https://outro.example/"
	p.set("PUT conversations/"+chatID+"/messages/"+id, `null`)
	p.mu.Lock()
	p.pages = map[string]string{guide: guidePage, other: `{"title":"Outro"}`}
	p.mu.Unlock()
	had := `[{"@type":"http://schema.skype.com/HyperLink","itemid":"0","url":"` + guide + `","previewenabled":true,"preview":{"title":"Como era","unknown":1}}]`
	for _, c := range []struct{ name, links, blocks, title string }{
		{"the same link", had, linkBlocks(guide), "Como era"},
		{"no link", had, "", ""},
		{"another link", had, linkBlocks(other), "Outro"},
		{"taken out before", "[]", linkBlocks(guide), ""},
		{"never had one", "", linkBlocks(guide), ""},
		{"with the last slash", strings.ReplaceAll(had, guide, other), linkBlocks(strings.TrimSuffix(other, "/")), "Como era"},
	} {
		props := obj{}
		if c.links != "" {
			props["links"] = c.links
		}
		raw, _ := json.Marshal(obj{"id": id, "messagetype": "RichText/Html", "content": `<p>veja <a href="` + strings.ReplaceAll(guide, "&", "&amp;") + `">isto</a></p>`, "properties": props})
		p.set("conversations/"+chatID+"/messages/"+id+"?", string(raw))
		if r := call("chat.update", "channel", ch, "ts", ts, "text", "agora", "blocks", c.blocks); r["ok"] != true {
			t.Fatalf("%s: %v", c.name, r)
		}
		l, ok := p.lastLinks(t)
		if (c.title != "") != (len(l) == 1) || ok && l[0].Preview.Title != c.title {
			t.Errorf("%s: %+v", c.name, l)
		}
	}
}

// A preview that came shows its picture, through Teams, and who sent it takes it out.
func TestShowAndRemoveLinkPreview(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	ch := b.byConv[chatID]
	call("conversations.history", "channel", ch)
	links := func(picture, meta string) string {
		return `[{"url":"` + guide + `","previewenabled":true,"preview":{"title":"Guia","description":"d","previewurl":"` + picture + `","previewmeta":` + meta + `}}]`
	}
	for _, c := range []struct{ name, picture, meta, in string }{
		{"wide", "https://guia.example/capa.png", `{"width":1200,"height":630}`, "image"},
		{"small", "https://guia.example/capa.png", `{"width":120,"height":120}`, "thumb"},
		{"tall", "https://guia.example/capa.png", `{"width":600,"height":900}`, "thumb"},
		{"no size", "https://eu-prod.asyncgw.teams.microsoft.com/urlp/v1/url/content?url=x", `null`, "thumb"},
		{"not a picture's address", "javascript:alert(1)", `{"width":1200,"height":630}`, ""},
		{"none", "", `{}`, ""},
	} {
		m, _, _, ok := b.translate(rawOf(`<p><a href="`+guide+`">isto</a></p>`, map[string]any{"links": links(c.picture, c.meta)}))
		if !ok || len(m.Attachments) != 1 {
			t.Fatalf("%s: %+v", c.name, m.Attachments)
		}
		a := m.Attachments[0]
		where := ""
		switch ours := b.base + "img/teams/media/"; {
		case strings.HasPrefix(a.ImageURL, ours) && a.ThumbURL == "" && a.ImageWidth == 1200:
			where = "image"
		case strings.HasPrefix(a.ThumbURL, ours) && a.ImageURL == "":
			where = "thumb"
		case a.ImageURL != "" || a.ThumbURL != "":
			where = a.ImageURL + a.ThumbURL
		}
		if where != c.in {
			t.Errorf("%s: in %q, not %q", c.name, where, c.in)
		}
	}

	const id, ts = "1700000001000", "1700000001.000000"
	w := b.Session().World
	shown, _, _, _ := b.translate(rawOf(`<p>x</p>`, map[string]any{"links": links("", "{}")}))
	p.set("conversations/"+chatID+"/messages/"+id+"?", `{"id":"`+id+`","messagetype":"RichText/Html","content":"<p>oi <span itemid=\"0\">Ana</span></p>","properties":{"links":"[{}]","mentions":"[{\"itemid\":0}]","importance":"high"}}`)
	p.set("PUT conversations/"+chatID+"/messages/"+id, `null`)
	remove := func() map[string]any {
		return call("chat.deleteAttachment", "channel", ch, "ts", ts, "attachment", "100")
	}
	m, ok := w.Message(ch, ts)
	if !ok || m.User != demo.SelfID {
		t.Fatalf("the message isn't the viewer's: %+v", m)
	}
	w.Change(ch, ts, func(m *slack.Message) { m.Attachments = shown.Attachments })
	if r := remove(); r["ok"] != true {
		t.Fatal(r)
	}
	p.mu.Lock()
	sent := p.sent[len(p.sent)-1]
	p.mu.Unlock()
	for _, want := range []string{`"links":"[]"`, `"importance":"high"`, `"mentions":"[{\"itemid\":0}]"`, `itemid=\"0\"`} {
		if !strings.Contains(strings.NewReplacer(`\u003c`, "<", `\u003e`, ">").Replace(sent), want) {
			t.Errorf("%s isn't in %s", want, sent)
		}
	}
	if m, _ := w.Message(ch, ts); len(m.Attachments) != 0 {
		t.Errorf("still there: %+v", m.Attachments)
	}
	n := len(p.asked)
	if r := remove(); r["ok"] == true || len(p.asked) != n {
		t.Errorf("one that isn't there: %v", r)
	}
}

// What is being written is asked about only when the link is whole, and when it is
// for somebody in Teams.
func TestDraftedLink(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	at := func(ch string) string { return `[{"channel_id":"` + ch + `"}]` }
	draft := func(link, to string) {
		t.Helper()
		if r := call("drafts.create", "blocks", linkBlocks(link), "destinations", to, "client_msg_id", "x"); r["ok"] != true {
			t.Fatal(r)
		}
	}
	started := time.Now()
	draft("https://ninguem.example/", `[]`)
	draft("https://agente.example/", at(agentConv))
	draft("https://guia.example/seg", at(b.byConv[chatID]))
	draft("https://guia.example/segundo", at(b.byConv[chatID]))
	eventually(t, "the link that stayed", func() bool { return p.count("INFO ") > 0 })
	if took := time.Since(started); took < linkTyped {
		t.Errorf("asked after %v", took)
	}
	time.Sleep(50 * time.Millisecond)
	if n := p.count("INFO "); n != 1 || p.count("INFO https://guia.example/segundo") != 1 {
		t.Errorf("%d were asked about", n)
	}
	// given up before it was asked about
	draft("https://guia.example/apagado", at(b.byConv[chatID]))
	if r := call("drafts.delete", "draft_id", "x"); r == nil {
		t.Fatal("no answer")
	}
	draft("https://guia.example/trocado", at(b.byConv[chatID]))
	call("drafts.create", "blocks", `[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"oi"}]}]}]`, "destinations", at(b.byConv[chatID]), "client_msg_id", "x")
	time.Sleep(linkTyped + 200*time.Millisecond)
	if n := p.count("INFO "); n != 1 {
		t.Errorf("%d were asked about, with what was given up", n)
	}
}

// Trouble that isn't about the page isn't taken for an answer about it.
func TestLinkPreviewTrouble(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	p.set("POST conversations/"+chatID+"/messages", `{"OriginalArrivalTime":1700000009000}`)
	p.mu.Lock()
	p.pages = map[string]string{guide: "503"}
	p.mu.Unlock()
	previews := func() int {
		t.Helper()
		if r := call("chat.postMessage", "channel", b.byConv[chatID], "text", guide, "blocks", linkBlocks(guide)); r["ok"] != true {
			t.Fatal(r)
		}
		l, _ := p.lastLinks(t)
		return len(l)
	}
	if n := previews(); n != 0 {
		t.Errorf("%d previews while it fails", n)
	}
	for range 3 { // a draft being saved doesn't insist
		call("drafts.create", "blocks", strings.Replace(linkBlocks(guide), `"veja "`, `"veja isto: "`, 1), "destinations", `[{"channel_id":"`+b.byConv[chatID]+`"}]`, "client_msg_id", "x")
	}
	b.look(guide, false)
	if n := p.count("INFO "); n != 1 {
		t.Errorf("asked %d times", n)
	}
	p.mu.Lock()
	p.pages[guide] = guidePage
	p.mu.Unlock()
	if n := previews(); n != 1 {
		t.Errorf("%d previews after it answers again", n)
	}
}

func TestLastSaid(t *testing.T) {
	const a = `<a href="http://www.guia.example">www.guia.example</a>`
	for content, want := range map[string]bool{
		"<p>veja " + a + "</p>":                          true,
		"<p>veja <b>" + a + "</b> </p><p>&nbsp;</p>":     true,
		"<ul><li>um</li><li>" + a + "</li></ul>":         true,
		"<p>" + a + " e</p>":                             false,
		"<p>" + a + "</p><p>mais</p>":                    false,
		"<p>" + a + ` <img alt="🎉" src="https://x"></p>`: false,
		"": false,
	} {
		if got := lastSaid(content) == "http://www.guia.example"; got != want {
			t.Errorf("%s: %v", content, got)
		}
	}
}
