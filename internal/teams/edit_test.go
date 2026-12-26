package teams

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/some-du6e/clack/internal/slack"
)

const (
	replyHTML = `<blockquote itemscope="" itemtype="http://schema.skype.com/Reply" itemid="1700000001000"><strong itemprop="mri" itemid="8:orgid:ana">Ana Modelo</strong><span itemprop="time" itemid="1700000001000"></span><p itemprop="preview">vamos às dez? 😂 a &lt; b</p></blockquote>`
	amsImage  = `<img itemscope="" itemtype="http://schema.skype.com/AMSImage" src="https://eu-api.asm.skype.com/v1/objects/0-x/views/imgo" width="10" height="10" alt="imagem"/>`
)

func rawOf(content string, props map[string]any) rawMessage {
	m := rawMessage{ID: "1700000009000", From: "8:orgid:me", MessageType: "RichText/Html", Content: content, ConversationLink: "https://x/conversations/" + chatID, Properties: map[string]json.RawMessage{}}
	for k, v := range props {
		m.Properties[k], _ = json.Marshal(v)
	}
	return m
}

// What the editor shows, sent again with a word changed, keeps the rest.
func TestEditKeepsTheRest(t *testing.T) {
	b, _, _ := serveRemoteAs(t, true)
	files := `[{"fileName":"plano.xlsx","objectUrl":"https://contoso.example/plano.xlsx"}]`
	shown := func(m rawMessage) slack.Message {
		t.Helper()
		out, _, _, ok := b.translate(m)
		if !ok {
			t.Fatal("not shown")
		}
		return out
	}
	html := func(m slack.Message, from, to string) string {
		t.Helper()
		raw := strings.Replace(string(m.Blocks), from, to, 1)
		if from != to && raw == string(m.Blocks) {
			t.Fatalf("%q isn't in %s", from, raw)
		}
		s, _ := toTeams(json.RawMessage(raw), "", b.who, b.emojiHTML)
		return s
	}
	for _, c := range []struct {
		name, content string
		props         map[string]any
		from, to      string
		has, hasnt    []string
		subject       any
		quotes, pics  int
	}{
		{name: "file", content: "<p>segue o plano</p>", props: map[string]any{"files": files, "importance": "high"}, from: "segue", to: "aqui vai", has: []string{"aqui vai o plano"}, hasnt: []string{"segue"}},
		{name: "answer", content: replyHTML + "<p>pode ser</p>", from: "pode ser", to: "combinado", has: []string{"combinado"}, quotes: 1},
		{name: "answer taken out", content: replyHTML + "<p>pode ser</p>", from: "vamos às dez?", to: "outra coisa", has: []string{"outra coisa"}},
		{name: "two answers", content: replyHTML + strings.ReplaceAll(replyHTML, "dez", "onze") + "<p>pode ser</p>", from: "pode ser", to: "combinado", quotes: 2},
		{name: "title", content: "<p>texto</p>", props: map[string]any{"subject": "Aviso 🎉 geral"}, from: "texto", to: "corpo", has: []string{"corpo"}, hasnt: []string{"Aviso"}, subject: "Aviso 🎉 geral"},
		{name: "new title", content: "<p>texto</p>", props: map[string]any{"subject": "Aviso"}, from: "Aviso", to: "Convite", has: []string{"texto"}, hasnt: []string{"Convite"}, subject: "Convite"},
		{name: "picture", content: "<p>veja</p><p>" + amsImage + "</p>", from: "veja", to: "olhe", has: []string{"olhe"}, pics: 1},
		{name: "all", content: replyHTML + "<p>veja " + amsImage + "</p>", props: map[string]any{"files": files}, from: "veja", to: "olhe", has: []string{"olhe"}, quotes: 1, pics: 1},
		{name: "nothing changed", content: replyHTML + "<p>veja</p>", props: map[string]any{"subject": "Aviso"}, has: []string{"veja"}, quotes: 1, subject: "Aviso"},
	} {
		old := rawOf(c.content, c.props)
		m := shown(old)
		got, props, err := edited(old, html(m, "", ""), html(m, c.from, c.to))
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		for _, s := range c.has {
			if !strings.Contains(got, s) {
				t.Errorf("%s: no %q in %s", c.name, s, got)
			}
		}
		for _, s := range c.hasnt {
			if strings.Contains(got, s) {
				t.Errorf("%s: %q in %s", c.name, s, got)
			}
		}
		if q, p := strings.Count(got, `itemtype="http://schema.skype.com/Reply"`), strings.Count(got, "AMSImage"); q != c.quotes || p != c.pics || strings.Count(got, "<blockquote") != max(c.quotes, strings.Count(got, "outra coisa")) {
			t.Errorf("%s: %d answers and %d pictures in %s", c.name, q, p, got)
		}
		if props["subject"] != c.subject {
			t.Errorf("%s: title %v", c.name, props["subject"])
		}
		if want := c.props["files"]; props["files"] != want {
			t.Errorf("%s: files %v", c.name, props["files"])
		}
		// and it reads as it should afterwards
		again := old
		again.Content = got
		if c.subject != nil {
			again.Properties = map[string]json.RawMessage{}
			again.Properties["subject"], _ = json.Marshal(props["subject"])
		}
		if want, have := html(m, c.from, c.to), html(shown(again), "", ""); squeezed(want) != squeezed(have) {
			t.Errorf("%s: reads as\n%s\nwant\n%s", c.name, have, want)
		}
	}
	// an answer sent from here isn't in the editor, and stays
	if got, _, _ := edited(rawOf(replyHTML+"<p>ok</p>", nil), "<p>ok</p>", "<p>certo</p>"); !strings.HasPrefix(got, "<blockquote") || !strings.HasSuffix(got, "<p>certo</p>") {
		t.Errorf("sent from here: %s", got)
	}
	if _, _, err := edited(rawOf("", map[string]any{"cards": `[{"contentType":"application/vnd.microsoft.card.adaptive","content":"{\"type\":\"AdaptiveCard\",\"body\":[{\"type\":\"TextBlock\",\"text\":\"x\"}]}"}]`}), "", "<p>x</p>"); err == nil {
		t.Error("a card was edited away")
	}
}

func TestEditSendsTheFilesAgain(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	ch := b.byConv[chatID]
	call("conversations.history", "channel", ch)
	const id = "1700000001000"
	p.set("conversations/"+chatID+"/messages/"+id+"?", `{"id":"`+id+`","messagetype":"RichText/Html","content":"<p>a &lt; b</p>","properties":{"files":"[{\"fileName\":\"plano.xlsx\"}]"}}`)
	p.set("PUT conversations/"+chatID+"/messages/"+id, `null`)
	if r := call("chat.update", "channel", ch, "ts", "1700000001.000000", "text", "novo texto"); r["ok"] != true {
		t.Fatal(r)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	var body struct {
		Content    string
		Properties map[string]string
	}
	if err := json.Unmarshal([]byte(p.sent[len(p.sent)-1]), &body); err != nil {
		t.Fatal(err)
	}
	if body.Content != "<p>novo texto</p>" || body.Properties["files"] != `[{"fileName":"plano.xlsx"}]` || body.Properties["edittime"] == "" {
		t.Errorf("sent %+v", body)
	}
}
