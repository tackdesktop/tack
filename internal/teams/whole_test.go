package teams

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/slack"
)

// What is sent again or to somebody else carries the whole of a message: these
// are the kinds that lost something.

const wholeID, wholeTS = "1700000009000", "1700000009.000000"

// put has the message made of content and props in the chat, as it came and
// as Teams answers with it; puts are what is sent of it.
func put(t *testing.T, b *Bridge, p *fakePage, content string, props map[string]any) (ch string, m slack.Message, puts *[]string) {
	t.Helper()
	m = forwardedIn(t, b, chatID, content, props)
	m.User = b.userID(b.tenant.Self)
	ch, _ = b.idOf(chatID)
	b.sess.World.Merge(ch, []slack.Message{m}, nil)
	raw, _ := json.Marshal(map[string]any{"id": wholeID, "from": "8:orgid:me", "conversationLink": "https://x/conversations/" + chatID, "messagetype": "RichText/Html", "content": content, "properties": props})
	puts = new([]string)
	p.mu.Lock()
	p.hook = func(method, url, body string, _ bool) (int, string) {
		switch {
		case method == "GET" && strings.Contains(url, "/messages/"+wholeID):
			return 200, string(raw)
		case method == "PUT":
			var sent struct{ Content string }
			_ = json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(body, "["), "]")), &sent)
			*puts = append(*puts, sent.Content)
			return 200, "{}"
		}
		return 0, ""
	}
	p.mu.Unlock()
	return ch, m, puts
}

func TestEditWhole(t *testing.T) {
	typed := func(s string) string {
		return `{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"` + s + `"}]}]}`
	}
	from := map[string]any{"originalMessageContext": map[string]any{"originalSender": "8:orgid:ana", "messageId": "1700000001000", "originalThreadId": chatID}}
	quote := forwardStart + `><p>dela</p></blockquote>`
	called := `<span itemscope="" itemtype="` + mentionType + `" itemid="0">Ana Modelo</span>`
	for _, c := range []struct {
		name, content string
		props         map[string]any
		blocks, want  string // want "": it is refused
	}{
		{"the word video", "<p>video</p>", nil, typed("certo"), "<p>certo</p>"},
		{"the word video in bold", "<p>manda o <strong>video</strong></p>", nil, typed("certo"), "<p>certo</p>"},
		{"a title and a rule, as the editor has them", "<h2>Tempo</h2><p>antes</p><hr><p>depois</p>", nil,
			`{"type":"header","text":{"type":"plain_text","text":"Tempo :tada: <1> :nada:","emoji":true},"level":2},` + typed("antes!") + `,{"type":"divider"},` + typed("depois"),
			"<h2>Tempo 🎉 &lt;1&gt; :nada:</h2><p>antes!</p><hr><p>depois</p>"},
		{"a title with a link, left as it was", `<h2>Ver <a href="https://site.example/p">o plano</a></h2><p>antes</p>`, nil,
			`{"type":"header","text":{"type":"plain_text","text":"Ver o plano"},"level":2},` + typed("certo"), `<h2>Ver <a href="https://site.example/p">o plano</a></h2><p>certo</p>`},
		{"a title with a link, taken out", `<h2>Ver <a href="https://site.example/p">o plano</a></h2><p>antes</p>`, nil, typed("certo"), "<p>certo</p>"},
		{"a title with a link, changed", `<h2>Ver <a href="https://site.example/p">o plano</a></h2><p>antes</p>`, nil,
			`{"type":"header","text":{"type":"plain_text","text":"Ver o outro"},"level":2},` + typed("certo"), ""},
		{"a title that calls somebody", "<h2>Com " + called + "</h2><p>antes</p>", nil, `{"type":"header","text":{"type":"plain_text","text":"Com Ana Modelo"},"level":2},` + typed("certo"), ""},
		{"what follows what it forwards", "<p>nota</p>" + quote + "<p>fim</p>", from, typed("certo"), "<p>certo</p>" + quote},
		{"a quote that doesn't say where it is from", "<p>nota</p>" + quote, nil, typed("certo"), "<p>certo</p>"},
		{"somebody called in what it forwards", "<p>nota</p>" + forwardStart + "><p>oi " + called + "</p></blockquote>", from, typed("certo"), "<p>certo</p>" + forwardStart + "><p>oi Ana Modelo</p></blockquote>"},
		{"a video of another kind", `<p>nota</p><video src="https://eu-api.asm.skype.com/v1/objects/0-x/views/video" itemtype="http://schema.skype.com/Other">Video-Clip</video>`, nil, typed("certo"), ""},
	} {
		b, p, _ := serveRemoteAs(t, true)
		ch, _, puts := put(t, b, p, c.content, c.props)
		err := b.Edit(ch, wholeTS, slack.Message{Text: "certo", Blocks: json.RawMessage("[" + c.blocks + "]")})
		if got := strings.Join(*puts, "|"); got != c.want || (err != nil) != (c.want == "") {
			t.Errorf("%s: %q, not %q (%v)", c.name, got, c.want, err)
		}
	}
}

// A card goes only with its message: what would send it again without is refused.
func TestUnpreviewKeepsCards(t *testing.T) {
	link := `<p><a href="https://site.example/a">https://site.example/a</a></p>`
	for name, card := range map[string]string{
		"":             "",
		"announcement": `{"contentType":"` + bannerCard + `","content":"{\"colorTheme\":\"blue\"}"}`,
		"component":    `{"contentType":"` + loopCard + `","content":{"componentUrl":"https://site.example/a"}}`,
		"voice":        `{"contentType":"` + audioCard + `","content":{"duration":"PT9S","media":[{"url":"https://eu-api.asm.skype.com/v1/objects/0-a/views/audio"}]}}`,
	} {
		b, p, _ := serveRemoteAs(t, true)
		props := map[string]any{"links": `[{"url":"https://site.example/a","preview":{"title":"Título","description":"d"}}]`}
		if card != "" {
			props["cards"] = "[" + card + "]"
		}
		ch, _, puts := put(t, b, p, link, props)
		if err := b.Unpreview(ch, wholeTS); (err != nil) != (card != "") || (len(*puts) == 0) != (card != "") {
			t.Errorf("%q: %v, %v", name, err, *puts)
		}
	}
}

func TestForwardWhole(t *testing.T) {
	b, p, _ := serveRemoteAs(t, true)
	table := `<table><tr><td>Rota</td><td style="text-align: right">Tempo</td></tr><tr><td>busca</td><td style="text-align: right">340</td></tr></table>`
	for _, c := range []struct {
		name, content string
		props         map[string]any
		want          []string
	}{
		{"a table", table, nil, []string{"Alex Exemplo", "<table>", "busca", `<td style="text-align:right">`}},
		{"a title", "<h1>Tempo</h1><p>de resposta</p>", nil, []string{"<h1>Tempo</h1><p>de resposta</p>"}},
		{"what forwards another", "<p>veja</p>" + forwardStart + `><p>dela</p></blockquote>`, map[string]any{
			"originalMessageContext": map[string]any{"originalSender": "8:orgid:ana", "messageId": "1700000001000", "originalThreadId": chatID,
				"files": `[{"fileName":"plano.xlsx","objectUrl":"https://contoso.example/plano.xlsx"}]`}},
			[]string{"Alex Exemplo", "veja", "Ana Modelo", "dela", "FILES plano.xlsx"}},
		{"a clip", clipOf, nil, []string{"veja", "l/message/" + chatID + "/" + wholeID}},
	} {
		ch, m, _ := put(t, b, p, c.content, c.props)
		got, files, err := b.forwarded(context.Background(), chatID, `<p><a href="https://`+b.tenant.Domain+`.slack.com/archives/`+ch+`/p`+strings.Replace(wholeTS, ".", "", 1)+`">x</a></p>`)
		if strings.Contains(files, "plano.xlsx") {
			got += "FILES plano.xlsx"
		}
		for _, w := range c.want {
			if !strings.Contains(got, w) || err != nil {
				t.Errorf("%s: no %q in %q, %v", c.name, w, got, err)
			}
		}
		if strings.Contains(files, "asm.skype.com") {
			t.Errorf("%s: a file nobody can open: %s", c.name, files)
		}
		if len(m.Attachments) > 0 && m.Attachments[0].IsShare {
			only, _, _ := put(t, b, p, forwardStart+`><p>dela</p></blockquote>`, c.props)
			if q := b.quoted(only, wholeTS); !strings.Contains(q, ">dela<") {
				t.Errorf("an answer to it quotes nothing: %s", q)
			}
		}
	}
}

// The words of a table's own tags are words in it.
func TestTableOfTags(t *testing.T) {
	for _, w := range []string{"td", "tr", "table"} {
		_, blocks := toSlack(`<table><tr><td>Tag</td><td>Uso</td></tr><tr><td>`+w+`</td><td>x</td></tr></table>`, nil)
		var bs []slackBlock
		if json.Unmarshal(blocks, &bs) != nil || len(bs) != 1 || len(bs[0].Rows) != 2 || len(bs[0].Rows[1]) != 2 {
			t.Errorf("%s: %s", w, blocks)
		}
	}
}

// A conversation whose last message is of people nobody told us about opens all
// the same, and they have a name as soon as the directory gives it.
func TestEventAtTheStart(t *testing.T) {
	for _, kind := range []string{"DeleteMember", "AddMember"} {
		p, tag := newFakePage(), strings.ToLower(kind)
		key, was := "/api/csa/amer/api/v3/teams/users/me", `{"id":"1700000000500","messageType":"ThreadActivity/AddMember"}`
		if !strings.Contains(p.answer[key], was) {
			t.Fatal("no such message")
		}
		p.answer[key] = strings.Replace(p.answer[key], was, `{"id":"1700000000500","messageType":"ThreadActivity/`+kind+`","from":"19:m@thread.v2","content":"<`+tag+`><initiator>8:orgid:ana</initiator><target>8:orgid:foi1</target><target>8:orgid:foi2</target></`+tag+`>"}`, 1)
		r := &Remote{page: p, write: true}
		tn, err := r.tenant(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		tn.Users = tn.Users[:1] // as when the directory didn't answer
		b := New(tn, func(string, string, any) {})
		b.remote = r
		ln, err := Listen()
		if err != nil {
			t.Fatal(err)
		}
		if err := b.Serve(ln); err != nil {
			t.Fatal(err)
		}
		c, err := b.Session().NewClient()
		if err != nil {
			t.Fatal(err)
		}
		us, err := c.UsersInfo(context.Background(), []string{b.userID("8:orgid:foi1"), b.userID("8:orgid:foi2")})
		if err != nil {
			t.Error(err)
		}
		named := map[string]bool{}
		for _, u := range us {
			named[u.ID] = u.RealName != ""
		}
		for _, mri := range []string{"8:orgid:foi1", "8:orgid:foi2"} {
			if !named[b.userID(mri)] {
				t.Errorf("%s: %s isn't anybody", kind, mri)
			}
		}
		b.Close()
	}
}

func TestEventNamesAndCounts(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	p.set("/beta/users/fetchShortProfile", `{"value":[{"mri":"8:orgid:bia","displayName":"Bia Modelo"},{"mri":"8:orgid:caio","displayName":"Caio Modelo"}]}`)
	ch := b.byConv[chatID]
	b.sess.World.SetRead(ch, "1700000004.000000")
	raw := event("AddMember", "<addmember><initiator>8:orgid:ana</initiator><target>8:orgid:bia</target><target>8:orgid:caio</target><target>8:orgid:sumiu</target></addmember>")
	for range 2 {
		if err := b.sync(ch, []rawMessage{raw}); err != nil {
			t.Fatal(err)
		}
	}
	if bia, caio, gone := b.nameOf(b.userID("8:orgid:bia")), b.nameOf(b.userID("8:orgid:caio")), b.nameOf(b.userID("8:orgid:sumiu")); bia != "Bia Modelo" || caio != "Caio Modelo" || gone != unknownName {
		t.Errorf("%q, %q and %q", bia, caio, gone)
	}
	if n := p.count("fetchShortProfile"); n > 2 { // the start's, and one for the event
		t.Errorf("the directory was asked %d times", n)
	}
	if n := call("client.counts")["ims"].([]any)[0].(map[string]any)["mention_count"]; n != 0.0 {
		t.Errorf("people who came are %v unread messages", n)
	}
	for _, s := range b.sess.World.Summaries() {
		if s.ID == ch && s.Unread {
			t.Error("the brief says that there is something to read")
		}
	}
}

// A message made of a card's blocks is forwarded as its text says it, and who
// wrote what another forwards has a name even when nobody knows them.
func TestForwardWords(t *testing.T) {
	b, p, _ := serveRemoteAs(t, true)
	link := func(ch, ts string) string {
		return `<p><a href="https://` + b.tenant.Domain + `.slack.com/archives/` + ch + `/p` + strings.Replace(ts, ".", "", 1) + `">x</a></p>`
	}
	for name, blocks := range map[string]string{
		"a card's": `[{"type":"section","text":{"type":"mrkdwn","text":"O resumo"}},{"type":"actions","elements":[{"type":"button","action_id":"x","text":{"type":"plain_text","text":"Salvar"}}]}]`,
		"both":     `[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"parte"}]}]},{"type":"section","text":{"type":"mrkdwn","text":"resto"}}]`,
	} {
		ts := b.sess.World.Receive(agentConv, slack.Message{User: agentUser, Text: "O resumo inteiro", Blocks: json.RawMessage(blocks)})
		if got, _, err := b.forwarded(context.Background(), chatID, link(agentConv, ts)); err != nil || !strings.Contains(got, "O resumo inteiro") {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
	ch, m, _ := put(t, b, p, forwardStart+`><p>dela</p></blockquote>`, map[string]any{"originalMessageContext": map[string]any{"originalSender": "8:live:alguem", "messageId": "1700000001000", "originalThreadId": "19:z@thread.v2"}})
	if got, _, _ := b.forwarded(context.Background(), chatID, link(ch, wholeTS)); m.Attachments[0].AuthorName == "" || !strings.Contains(got, "<strong>"+m.Attachments[0].AuthorName+"</strong>") {
		t.Errorf("by %q: %q", m.Attachments[0].AuthorName, got)
	}
}

// What is kept on the disk shows before the sign-in is confirmed, also with an
// event of somebody without a name in it.
func TestEventFromDisk(t *testing.T) {
	b, _, _ := serveRemoteAs(t, true)
	b.archive = testArchive(t, t.TempDir())
	b.archive.add(chatID, []rawMessage{
		{ID: wholeID, MessageType: "RichText/Html", Content: "<p>do disco</p>", From: "8:orgid:ana", ConversationLink: "https://x/conversations/" + chatID},
		event("AddMember", "<addmember><initiator>8:orgid:ana</initiator><target>8:orgid:fora</target></addmember>"),
	}, true)
	b.archive.Flush()
	b.remote.gate = make(chan struct{})
	defer close(b.remote.gate)
	ch, done := b.byConv[chatID], make(chan bool, 1)
	go func() { done <- b.fromDisk(ch) }()
	select {
	case ok := <-done:
		if !ok || !b.sess.World.Has(ch, wholeTS) {
			t.Error("nothing is shown")
		}
	case <-time.After(5 * time.Second):
		t.Error("it waits for the sign-in")
	}
}

// Who wrote what the last message of a conversation forwards is asked about with
// the rest of the people, before there is a window to tell.
func TestForwardAtTheStart(t *testing.T) {
	p := newFakePage()
	key, was := "/api/csa/amer/api/v3/teams/users/me", `{"id":"1700000000500","messageType":"ThreadActivity/AddMember"}`
	content, _ := json.Marshal(forwardStart + `><p>dela</p></blockquote>`)
	p.answer[key] = strings.Replace(p.answer[key], was, `{"id":"1700000000500","messageType":"RichText/Html","from":"8:orgid:ana","conversationLink":"https://x/conversations/19:m@thread.v2","content":`+string(content)+
		`,"properties":{"originalMessageContext":{"originalSender":"8:orgid:bia","messageId":"1700000001000","originalThreadId":"19:z@thread.v2"}}}`, 1)
	p.set("/beta/users/fetchShortProfile", `{"value":[{"mri":"8:orgid:bia","displayName":"Bia Modelo"}]}`)
	r := &Remote{page: p, write: true}
	tn, err := r.tenant(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b := New(tn, func(string, string, any) {})
	b.remote = r
	ln, err := Listen()
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Serve(ln); err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	ch, _ := b.idOf("19:m@thread.v2")
	if m, ok := b.sess.World.Message(ch, "1700000000.500000"); !ok || len(m.Attachments) != 1 || m.Attachments[0].AuthorName != "Bia Modelo" {
		t.Errorf("%v %+v", ok, m.Attachments)
	}
}

// What was edited is kept as Teams gives it back: a title stays where it is when
// it is edited again before that.
func TestTitleStaysInText(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	ch, _, _ := put(t, b, p, "<p>antes</p>", nil)
	r := call("chat.update", "channel", ch, "ts", wholeTS, "text", "x", "blocks",
		`[{"type":"header","text":{"type":"plain_text","text":"Meta :tada: de :nada: hoje"},"level":1},{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"texto"}]}]},{"type":"divider"}]`)
	m, _ := b.sess.World.Message(ch, wholeTS)
	var bs []struct {
		Type     string
		Elements []struct {
			Type     string
			Level    int
			Elements []struct{ Type, Text, Name string }
		}
	}
	if err := json.Unmarshal(m.Blocks, &bs); err != nil || r["ok"] != true || len(bs) != 1 || bs[0].Type != "rich_text" || len(bs[0].Elements) != 3 {
		t.Fatalf("%v, %v: %s", r["ok"], err, m.Blocks)
	}
	h := bs[0].Elements[0]
	if h.Type != "rich_text_header" || h.Level != 1 || len(h.Elements) != 3 || h.Elements[1].Name != "tada" || h.Elements[2].Text != " de :nada: hoje" || bs[0].Elements[1].Type != "rich_text_section" || bs[0].Elements[2].Type != "rich_text_divider" {
		t.Errorf("%s", m.Blocks)
	}
}

func TestHeaded(t *testing.T) {
	link := `<a href="https://site.example/p">o plano</a>`
	org := `<span contenteditable="false"><img alt="festa" itemid="festa;0-x" itemtype="` + orgEmojiType + `" src="https://x.example/a" style="width:20px;height:20px;"></span>`
	for _, c := range []struct{ name, old, now, want string }{ // want "": refused; the link's title is what matters
		{"the same", `<h2>Ver ` + link + `</h2><p>a</p>`, `<h2>Ver o plano</h2><p>b</p>`, `<h2>Ver ` + link + `</h2><p>b</p>`},
		{"with an emoji of the organization", `<h2>Ver ` + link + ` ` + org + `</h2>`, `<h2>Ver o plano ` + org + `</h2><p>b</p>`, `<h2>Ver ` + link},
		{"one out, and the link's changed", `<h1>Geral</h1><h2>Ver ` + link + `</h2>`, `<h2>Ver o plano B</h2>`, ""},
		{"one out, and the link's as it was", `<h1>Geral</h1><h2>Ver ` + link + `</h2>`, `<h2>Ver o plano</h2>`, `<h2>Ver ` + link + `</h2>`},
		{"two alike, and the second has it", `<h2>o plano</h2><p>x</p><h2>` + link + `</h2>`, `<h2>o plano</h2><p>y</p><h2>o plano</h2>`, `<h2>o plano</h2><p>y</p><h2>` + link + `</h2>`},
		{"two alike, and one left", `<h2>o plano</h2><h2>` + link + `</h2>`, `<h2>o plano</h2>`, ""},
		{"two alike, each with its link, and one left", `<h2><a href="https://site.example/1">o plano</a></h2><h2>` + link + `</h2>`, `<h2>o plano</h2>`, ""},
		{"no link", `<h2>um</h2>`, `<h2>dois</h2><p>x<br>y</p>`, `<h2>dois</h2><p>x<br>y</p>`},
	} {
		if got, ok := headed(c.old, c.now); ok != (c.want != "") || !strings.HasPrefix(got, c.want) {
			t.Errorf("%s: %v %q", c.name, ok, got)
		}
	}
}

// An answer that quotes a message goes as one whatever is written in it, and is
// kept with its quote apart.
func TestQuoteWithTitle(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	ch, _, _ := put(t, b, p, "<p>x</p>", nil)
	call("conversations.history", "channel", ch)
	p.set("POST conversations/"+chatID+"/messages", `{"OriginalArrivalTime":1700000020000}`)
	blocks := slack.WithQuote(slack.QuoteBlock("1700000002.000000", "Ana Modelo", "oi"), json.RawMessage(
		`[{"type":"header","text":{"type":"plain_text","text":"Resumo"},"level":1},{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"feito"}]}]}]`))
	r := call("chat.postMessage", "channel", ch, "text", "x", "blocks", string(blocks), "client_msg_id", "c1")
	p.mu.Lock()
	sent := strings.Join(p.sent, "\n")
	p.mu.Unlock()
	if r["ok"] != true || !strings.Contains(sent, "schema.skype.com/Reply") || !strings.Contains(sent, "Resumo") {
		t.Fatalf("%v: %s", r, sent)
	}
	ts, _ := r["ts"].(string)
	m, _ := b.sess.World.Message(ch, ts)
	if of, rest := slack.CutQuote(m.Blocks); of != "1700000002.000000" || !strings.Contains(string(rest), "rich_text_header") || strings.Contains(string(rest), `"header"`) {
		t.Errorf("kept as %s", m.Blocks)
	}
}
