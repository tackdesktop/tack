package teams

import (
	"context"
	"encoding/json"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/slack"
)

// forwardedIn is a message with these properties, as the service sends it.
func forwardedIn(t *testing.T, b *Bridge, conv, content string, props map[string]any) slack.Message {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"id": "1700000009000", "from": "8:orgid:ana", "conversationLink": "https://x/v1/users/ME/conversations/" + conv, "messagetype": "RichText/Html", "content": content, "properties": props})
	if err != nil {
		t.Fatal(err)
	}
	var r rawMessage
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	m, _, _, ok := b.translate(r)
	if !ok {
		t.Fatal("it isn't shown")
	}
	return m
}

const quoteOf = `<blockquote itemtype="http://schema.skype.com/Forward">`

// A message forwarded in Teams is Slack's card of a shared one: who wrote it,
// what it says, its pictures and files, and where it is.
func TestForwarded(t *testing.T) {
	b, _, call := serveRemote(t)
	const team = "19:t@thread.tacv2"
	ch, _ := b.idOf(team)
	call("conversations.history", "channel", ch)
	from := map[string]any{"originalSender": "8:orgid:ana", "originalSentTime": "2023-11-14T22:13:25.000Z", "messageId": "1700000005000", "parentMessageId": "1700000004000", "originalThreadId": team, "messageType": "RichText/Html",
		"files": `[{"id":"9","fileName":"plano.docx","fileType":"docx","fileInfo":{"fileUrl":"https://contoso.sharepoint.com/a/plano.docx"}}]`}
	said := `<p>O plano <strong>novo</strong>, <span itemtype="http://schema.skype.com/Mention" itemid="0">Bia</span></p><blockquote><p>citado</p></blockquote><p><img itemtype="http://schema.skype.com/AMSImage" src="https://eu-api.asm.skype.com/v1/objects/0-eu-d1/views/imgo" width="640" height="360"></p>`
	m := forwardedIn(t, b, chatID, `<p>Veja, <span itemtype="http://schema.skype.com/Mention" itemid="0">Ana</span></p>`+quoteOf+said+`</blockquote>`, map[string]any{
		"originalMessageContext": from, "forwardTemplateId": "basic_forward_message_template",
		"mentions": `[{"@type":"http://schema.skype.com/Mention","itemid":0,"mri":"8:orgid:ana","mentionType":"person","displayName":"Ana"}]`})
	if !strings.Contains(m.Text, "Veja, <@") || strings.Contains(m.Text, "plano") || len(m.Files) != 0 || len(m.Attachments) != 1 {
		t.Fatalf("what was written with it: %q, %d files, %d cards", m.Text, len(m.Files), len(m.Attachments))
	}
	a := m.Attachments[0]
	if !a.IsShare || !a.IsMsgUnfurl || a.AuthorID != b.userID("8:orgid:ana") || a.AuthorName == "" || a.ChannelID != ch || string(a.TS) != `"1700000005.000000"` || !a.IsReplyUnfurl ||
		a.FromURL != "https://"+b.tenant.Domain+".slack.com/archives/"+ch+"/p1700000005000000?thread_ts=1700000004.000000&cid="+ch {
		t.Errorf("where it is from: %+v", a)
	}
	if !strings.Contains(a.Text, "novo") || !strings.Contains(a.Text, "@Bia") || strings.Contains(a.Text, "<@") || !strings.Contains(a.Text, "> citado") || len(a.MessageBlocks) != 1 {
		t.Errorf("what it says: %q, %d", a.Text, len(a.MessageBlocks))
	}
	if len(a.Files) != 2 || !slack.FileIsImage(&a.Files[0]) || a.Files[0].OriginalW != 640 || a.Files[1].Name != "plano.docx" {
		t.Errorf("its files: %+v", a.Files)
	}

	// from a conversation that isn't the viewer's, by somebody unknown, with the
	// property as a text, a title, and no note
	from = map[string]any{"originalSender": "8:orgid:longe", "originalSentTime": "2023-11-14T22:13:25.000Z", "originalThreadId": "19:outra@thread.v2",
		"cards": `[{"contentType":"application/vnd.microsoft.card.adaptive","content":"{\"type\":\"AdaptiveCard\",\"body\":[{\"type\":\"TextBlock\",\"text\":\"Aviso do sistema\"}],\"actions\":[{\"type\":\"Action.Submit\",\"title\":\"Aceitar\"},{\"type\":\"Action.OpenUrl\",\"title\":\"Abrir\",\"url\":\"https://contoso.example/a\"}]}"}]`}
	text, _ := json.Marshal(from)
	m = forwardedIn(t, b, chatID, quoteOf+`<p>Só isso</p></blockquote>`, map[string]any{"originalMessageContext": string(text), "subject": "Comunicado"})
	if a = m.Attachments[0]; m.Text != "" || len(m.Attachments) != 1 || a.FromURL != "" || a.ChannelID == "" || a.Text != "*Comunicado*\nSó isso" && a.Text != "Comunicado\nSó isso" || string(a.TS) != `"1700000005.000000"` {
		t.Errorf("from elsewhere: %q, %+v", m.Text, a)
	}
	if len(a.Children) != 1 || !strings.Contains(string(a.Children[0].Blocks), "Aviso do sistema") || !strings.Contains(string(a.Children[0].Blocks), "contoso.example") || strings.Contains(string(a.Children[0].Blocks), doCard) || strings.Contains(string(a.Children[0].Blocks), openCard) {
		t.Errorf("its card: %+v", a.Children)
	}

	// several in one
	m = forwardedIn(t, b, chatID, `<p>Dois</p>`+quoteOf+`<p>um</p></blockquote>`+quoteOf+`<p>dois</p></blockquote>`, map[string]any{"additionalMessageContext": true, "originalMessageContext": from, "originalMessageContext1": from})
	if len(m.Attachments) != 2 || m.Attachments[0].Text != "um" || m.Attachments[1].Text != "dois" || m.Attachments[1].ID != 2 || m.Text != "Dois" {
		t.Errorf("several: %q, %+v", m.Text, m.Attachments)
	}

	// with nothing of where it came from, or not closed, it is a quote as before
	for _, c := range []string{quoteOf + `<p>só</p></blockquote>`, quoteOf + `<p>só</p>`} {
		if m = forwardedIn(t, b, chatID, c, nil); len(m.Attachments) != 0 || !strings.Contains(m.Text, "> só") {
			t.Errorf("with no source: %q, %+v", m.Text, m.Attachments)
		}
	}
	if m = forwardedIn(t, b, chatID, quoteOf+`<p>só</p>`, map[string]any{"originalMessageContext": from}); len(m.Attachments) != 0 || !strings.Contains(m.Text, "só") {
		t.Errorf("not closed: %q", m.Text)
	}
}

// Editing the note leaves what it forwards as it was.
func TestEditKeepsForward(t *testing.T) {
	inside := quoteOf + `<p>original &amp; <img src="https://eu-api.asm.skype.com/v1/objects/0-eu-d1/views/imgo"></p></blockquote>`
	old := rawMessage{ID: "1", MessageType: "RichText/Html", Content: "<p>antes</p>" + inside, Properties: map[string]json.RawMessage{
		"originalMessageContext": json.RawMessage(`{"originalSender":"8:orgid:ana"}`), "forwardTemplateId": json.RawMessage(`"basic_forward_message_template"`), "subject": json.RawMessage(`"Título"`)}}
	content, props, err := edited(old, "<p>antes</p>", "<p>depois</p>")
	want := obj{"originalMessageContext": `{"originalSender":"8:orgid:ana"}`, "forwardTemplateId": "basic_forward_message_template", "subject": "Título"}
	if err != nil || content != "<p>depois</p>"+inside || !maps.Equal(props, want) {
		t.Errorf("%s, %v, %v", content, props, err)
	}
	if same := sameProps(old); same["originalMessageContext"] != want["originalMessageContext"] {
		t.Errorf("without changing the text: %v", same)
	}
}

// A picture of a forwarded document is learned in the card too.
func TestForwardedPicture(t *testing.T) {
	inSharePoint(t, map[string][]byte{"mediap.svc.ms": aPNG})
	b, p, _ := serveRemote(t)
	p.storageSays(answers(`{"results":[{"status":200,"body":` + described + `}]}`))
	from := map[string]any{"originalSender": "8:orgid:ana", "messageId": "1700000005000", "originalThreadId": "19:outra@thread.v2",
		"files": `[{"id":"1","fileName":"v0.mp4","fileType":"mp4","fileInfo":{"fileUrl":"` + docs + `v0.mp4"}}]`}
	m := forwardedIn(t, b, chatID, quoteOf+`<p>o vídeo</p></blockquote>`, map[string]any{"originalMessageContext": from})
	dm, _ := b.idOf(chatID)
	b.sess.World.Merge(dm, []slack.Message{m}, nil)
	f := m.Attachments[0].Files[0]
	if !slack.FileIsPlayableVideo(&f) {
		t.Fatalf("not a video: %+v", f)
	}
	if _, _, ok := b.poster(context.Background(), b.inlined[keyOf(b, f.ThumbVideo)]); !ok {
		t.Error("no picture")
	}
	got, _ := b.sess.World.Message(dm, m.TS)
	if f := got.Attachments[0].Files[0]; f.OriginalH != 1920 || m.Attachments[0].Files[0].OriginalH == 1920 {
		t.Errorf("its shape: %d, and of what was read before %d", f.OriginalH, m.Attachments[0].Files[0].OriginalH)
	}
}

// Forward has Teams itself send the message, with all that it has; what Teams
// doesn't take goes as a text.
func TestForwardByTeams(t *testing.T) {
	const at, other = "1700000002000000", "1700000001000000"
	link := func(b *Bridge, ts string) string {
		ch, _ := b.idOf(chatID)
		return "<https://" + b.tenant.Domain + ".slack.com/archives/" + ch + "/p" + ts + ">"
	}
	for _, c := range []struct {
		name   string
		text   func(b *Bridge) string
		thread string
		answer string // to the forward; "": it isn't asked for
		status int
		note   string // what goes along
		fails  bool
	}{
		{"with a note", func(b *Bridge) string { return "veja isso\n" + link(b, at) }, "", `[{"statusCode":201,"messageId":"1700000020000"}]`, 207, "<p>veja isso</p>", false},
		{"alone", func(b *Bridge) string { return link(b, at) }, "", `[{"statusCode":201,"messageId":1700000020000}]`, 207, "", false},
		{"with no id in the answer", func(b *Bridge) string { return link(b, at) }, "", `[{"statusCode":202}]`, 202, "", false},
		{"with one answer, and no list", func(b *Bridge) string { return link(b, at) }, "", `{"statusCode":"201","messageId":"1700000020000"}`, 200, "", false},
		{"with an answer of another kind", func(b *Bridge) string { return link(b, at) }, "", `{"results":"ok"}`, 200, "", false},
		{"refused", func(b *Bridge) string { return "veja " + link(b, at) }, "", `[{"statusCode":403,"error":{"code":1}}]`, 207, "<p>veja</p>", false},
		{"refused at once", func(b *Bridge) string { return "veja " + link(b, at) }, "", `{}`, 400, "<p>veja</p>", false},
		{"lost on the way", func(b *Bridge) string { return link(b, at) }, "", `{}`, 502, "", true},
		{"in the middle of a text", func(b *Bridge) string { return "como em " + link(b, at) + " ontem" }, "", "", 0, "", false},
		{"two of them", func(b *Bridge) string { return link(b, at) + " " + link(b, other) }, "", "", 0, "", false},
		{"as an answer", func(b *Bridge) string { return link(b, at) }, other, "", 0, "", false},
		{"what isn't here", func(b *Bridge) string { return link(b, "1700000003000000") }, "", "", 0, "", false},
	} {
		b, p, call := serveRemoteAs(t, true)
		ch, _ := b.idOf(chatID)
		call("conversations.history", "channel", ch)
		if c.thread != "" {
			c.thread = c.thread[:10] + "." + c.thread[10:]
		}
		const try = "uma-vez"
		mine, _ := clientID(try)
		var asked, text []string
		down := c.fails
		p.mu.Lock()
		p.hook = func(method, url, body string, _ bool) (int, string) {
			switch {
			case strings.HasSuffix(url, "/messages/forward"):
				asked = append(asked, url, body)
				return c.status, c.answer
			case method == "POST" && strings.HasSuffix(url, "/messages"):
				text = append(text, body)
				return 201, `{"OriginalArrivalTime":1700000021000}`
			case method == "GET" && strings.Contains(url, "/messages?") && len(asked) > 0 && !down:
				return 200, `{"messages":[{"id":"1700000020000","clientmessageid":"` + mine + `","messagetype":"RichText/Html","content":"x","from":"8:orgid:me"}]}`
			case method == "GET" && strings.Contains(url, "/messages?"):
				return 200, `{"messages":[]}`
			}
			return 0, ""
		}
		p.mu.Unlock()
		m := slack.Message{Text: c.text(b), ThreadTS: c.thread, ClientMsgID: try}
		ts, err := b.Send(ch, m)
		if (err != nil) != c.fails {
			t.Errorf("%s: %v", c.name, err)
		}
		if c.answer == "" {
			if len(asked) != 0 || len(text) != 1 || ts != "1700000021.000000" {
				t.Errorf("%s: asked to forward %d times, sent %d texts", c.name, len(asked)/2, len(text))
			}
			continue
		}
		var sent struct {
			To       []string `json:"targetThreadIds"`
			IDs      []string `json:"messageIds"`
			Template string   `json:"templateId"`
			Message  struct {
				Client  string `json:"clientmessageid"`
				Content string `json:"content"`
			} `json:"additionalMessage"`
		}
		if len(asked) != 2 || json.Unmarshal([]byte(asked[1]), &sent) != nil || !strings.Contains(asked[0], "unq.gbl.spaces/messages/forward") || len(sent.To) != 1 || sent.To[0] != chatID || len(sent.IDs) != 1 || sent.IDs[0] != "1700000002000" ||
			sent.Template != "basic_forward_message_template" || sent.Message.Client != mine || sent.Message.Content != c.note {
			t.Errorf("%s: asked %q", c.name, asked)
		}
		refused := c.name != "lost on the way" && (c.status >= 400 || strings.Contains(c.answer, "403"))
		if want := map[bool]string{true: "1700000021.000000", false: "1700000020.000000"}[refused]; !c.fails && ts != want || (len(text) == 1) != refused {
			t.Errorf("%s: %s, and %d texts", c.name, ts, len(text))
		}
		if c.fails { // again: it didn't arrive, and goes as a text this time
			if ts, err = b.Send(ch, m); err != nil || ts != "1700000021.000000" || len(asked) != 2 || len(text) != 1 || !strings.Contains(text[0], "blockquote") {
				t.Errorf("%s, again: %s %v, %d texts", c.name, ts, err, len(text))
			}
		}
	}
}

// What is taken from a note's end leaves its tags closed.
func TestNoteEnds(t *testing.T) {
	for in, want := range map[string]string{
		"<p><strong>veja </strong></p>":                 "<p><strong>veja</strong></p>",
		"<ul><li>um</li><li>veja <br></li></ul>":        "<ul><li>um</li><li>veja</li></ul>",
		"<p>veja</p><p></p>":                            "<p>veja</p>",
		"<p>veja<br></p>":                               "<p>veja</p>",
		"<pre><code>x</code></pre><div> </div>":         "<pre><code>x</code></pre>",
		"<p>duas <br>linhas</p>":                        "<p>duas <br>linhas</p>",
		"<blockquote><p>a <em>b </em></p></blockquote>": "<blockquote><p>a <em>b</em></p></blockquote>",
	} {
		if got := noLine.ReplaceAllString(in, "$1"); got != want {
			t.Errorf("%s\n got  %s\n want %s", in, got, want)
		}
	}
}

// A meeting and an email that go as a text, where Teams refuses to forward them or
// they are quoted, say what they are.
func TestQuotedPosts(t *testing.T) {
	b, _, _ := serveRemoteAs(t, true)
	ch, _ := b.idOf(chatID)
	quote := func(content string, props map[string]any) (html, files, short string) {
		t.Helper()
		m := forwardedIn(t, b, chatID, content, props)
		b.sess.World.Merge(ch, []slack.Message{m}, nil)
		link := "https://" + b.tenant.Domain + ".slack.com/archives/" + ch + "/p" + strings.Replace(m.TS, ".", "", 1)
		html, files, err := b.forwarded(context.Background(), chatID, `<p>veja <a href="`+link+`">`+link+`</a></p>`)
		if err != nil {
			t.Fatal(err)
		}
		return html, files, preview(m)
	}
	day, hour := time.Unix(1799082000, 0).Format("02/01/2006"), time.Unix(1799082000, 0).Format("15:04")
	text, _, short := quote("", postedMeeting("ScheduledMeetingCreated", "Revisão <2>", `,"location":"Sala 2"`))
	for _, w := range []string{"Ana", "Reunião marcada", "Revisão &lt;2&gt;", day + ", " + hour + " – ", "Sala 2", `<a href="https://teams.microsoft.com/l/meetup-join/`, ">Entrar</a>"} {
		if !strings.Contains(text, w) {
			t.Errorf("no %q in %s", w, text)
		}
	}
	if strings.Contains(text, "!date") || strings.Contains(text, "manhã") || short != "Reunião marcada: Revisão <2>" {
		t.Errorf("%q in %s", short, text)
	}
	for _, once := range []string{"Reunião marcada", day, hour} {
		if n := strings.Count(text, once); n != 1 {
			t.Errorf("%q is there %d times: %s", once, n, text)
		}
	}
	if _, _, short = quote("", mergedProps(postedMeeting("ScheduledMeetingCreated", "R&D", ""), map[string]any{"importance": "high"})); short != "Reunião marcada: R&D" {
		t.Errorf("an important one is %q", short)
	}
	card := `[{"type":"section","text":{"type":"mrkdwn","text":"Deploy ok\nem :rocket: produção"}},{"type":"actions","elements":[{"type":"button","url":"https://site.example/d","text":{"type":"plain_text","text":":rocket: Ver"}},{"type":"button","text":{"type":"plain_text","text":"Aprovar"}}]}]`
	if got, want := b.cardText(json.RawMessage(card), "Deploy ok"), `<p>em 🚀 produção</p><p><a href="https://site.example/d">🚀 Ver</a></p>`; got != want {
		t.Errorf("a card: %s", got)
	}
	// said already, with a link in it
	card = `[{"type":"section","text":{"type":"mrkdwn","text":"Veja <https://site.example/a|aqui> hoje\nmais"}}]`
	if got := b.cardText(json.RawMessage(card), "Veja aqui hoje"); got != "<p>mais</p>" {
		t.Errorf("a card that begins with a link: %s", got)
	}
	if got := b.cardText(json.RawMessage(card), "Veja aqui"); !strings.Contains(got, ">aqui</a> hoje") {
		t.Errorf("a card that begins like the text: %s", got)
	}
	// what is there twice because it is so stays twice
	card = `[{"type":"section","fields":[{"type":"mrkdwn","text":"*Build*\nok"},{"type":"mrkdwn","text":"*Testes*\nfalhou"},{"type":"mrkdwn","text":"*Lint*\nok"},{"type":"mrkdwn","text":"*Deploy*\nfalhou"}]},{"type":"context","elements":[{"type":"mrkdwn","text":"No Teams: Aprovar"}]}]`
	got := b.cardText(json.RawMessage(card), "ok")
	if strings.Count(got, "ok") != 2 || strings.Count(got, "falhou") != 2 || strings.Count(got, "Aprovar") != 1 {
		t.Errorf("a card of results: %s", got)
	}
	two, _ := json.Marshal([]any{obj{"type": "markdown", "text": "```\nif a {\nx()\n}\nif b {\nx()\n}\n```"}})
	if code := b.passed("Ana", two, "x"); strings.Count(code, "x()") != 2 || strings.Count(code, "}") != 2 {
		t.Errorf("code: %s", code)
	}
	if got := b.passed("Ana", json.RawMessage(`[{"type":"markdown","text":"**Oi** <https://site.example/a|aqui>"}]`), "x"); !strings.Contains(got, `<p>Oi <a href="https://site.example/a">aqui</a></p>`) {
		t.Errorf("an agent's: %s", got)
	}
	withCard := map[string]any{"cards": `[{"contentType":"application/vnd.microsoft.card.hero","content":{"title":"R&D <2>","text":"x"}}]`}
	if _, _, short = quote("", withCard); short != "R&D <2>" {
		t.Errorf("a card is %q", short)
	}
	text, files, short := quote("<p>Bom dia,</p><p>O prazo é <b>sexta</b>.</p>", map[string]any{"subject": "Proposta", "emaildetails": aMail})
	if !strings.Contains(text, "<strong>Proposta</strong>") || !strings.Contains(text, "Bom dia,<br><br>O prazo é sexta.") || !strings.Contains(files, "Proposta.eml") || short != "Proposta" {
		t.Errorf("%q, %s in %s", short, files, text)
	}
	text, _, _ = quote("<p>oi</p>", map[string]any{"subject": "Aviso", "emaildetails": `{"from":{"name":"Ana"}}`})
	if !strings.Contains(text, "Aviso") || !strings.Contains(text, "oi") {
		t.Errorf("without an address: %s", text)
	}
}

// Neither loses what it is when a file or a link's preview is taken out of it.
func TestPostsStayWhole(t *testing.T) {
	b, p, _ := serveRemoteAs(t, true)
	ch, _ := b.idOf(chatID)
	for what, props := range map[string]map[string]any{
		"a meeting": postedMeeting("ScheduledMeetingCreated", "Revisão", ""),
		"an email":  {"subject": "Proposta", "emaildetails": aMail},
	} {
		props["files"] = `[{"id":"1","fileName":"a.docx","fileType":"docx","fileInfo":{"fileUrl":"https://contoso.sharepoint.com/a.docx"}}]`
		props["links"] = `[{"url":"https://site.example/a","preview":{"title":"A"}}]`
		raw, _ := json.Marshal(map[string]any{"id": "1700000009000", "from": "8:orgid:me", "conversationLink": "https://x/v1/users/ME/conversations/" + chatID, "messagetype": "RichText/Html", "content": "<p>x</p>", "properties": props})
		puts := 0
		p.mu.Lock()
		p.hook = func(method, url, _ string, _ bool) (int, string) {
			switch {
			case method == "PUT":
				puts++
			case method == "GET" && strings.Contains(url, "/messages/1700000009000"):
				return 200, string(raw)
			}
			return 0, ""
		}
		p.mu.Unlock()
		if err := b.TakeFile(ch, "1700000009.000000", slack.File{Name: "a.docx", URLPrivate: "https://contoso.sharepoint.com/a.docx"}); err == nil {
			t.Errorf("%s: a file was taken out", what)
		}
		if err := b.Unpreview(ch, "1700000009.000000"); err == nil {
			t.Errorf("%s: a preview was taken out", what)
		}
		if puts != 0 {
			t.Errorf("%s: it was sent again %d times", what, puts)
		}
	}
}

func mergedProps(all ...map[string]any) map[string]any {
	out := map[string]any{}
	for _, m := range all {
		maps.Copy(out, m)
	}
	return out
}
