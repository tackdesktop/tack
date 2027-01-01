package teams

import (
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/slack"
)

// A kind of message that Tack can't show says what it is and opens in Teams;
// only what Teams shows nowhere is left out.
func TestOtherKinds(t *testing.T) {
	b, _, _ := serveRemoteAs(t, true)
	for _, c := range []struct {
		kind, content, want string // want "": it isn't shown
		opens               bool
	}{
		{"RichText/Sms", "<p>cheguei &amp; já subo</p>", "cheguei &amp; já subo", false},
		{"RichText/Location", `<location latitude="1" longitude="2" address="Rua Um, 10"><a href="https://www.bing.com/maps?cp=1~2">Rua Um, 10</a></location>`, "<https://www.bing.com/maps?cp=1~2|Rua Um, 10>", false},
		{"RichText/Location", `<location address="Rua Um, 10"/>`, "Localização: Rua Um, 10", true},
		{"RichText/Location", `<location><a href="javascript:alert(1)">aqui</a></location>`, "Localização", true},
		{"RichText/Contacts", `<contacts alt="x"><c t="s" s="live:um" f="Bia &amp; Modelo"/><c t="s" s="live:dois" f="Caio"/></contacts>`, "Contato: Bia &amp; Modelo, Caio", true},
		{"RichText/Files", `<files alt="x"><file size="1" index="0">plano.docx</file></files>`, "Arquivo: plano.docx", true},
		{"RichText/UriObject", `<URIObject uri="https://api.asm.skype.com/v1/objects/0-a"></URIObject>`, "Mensagem que só o Teams mostra", true},
		{"RichText/FromTomorrow", "", "Mensagem que só o Teams mostra", true},
		{"Poll", "{}", "Mensagem que só o Teams mostra", true},
		{"RichText/CallLogProtectionFlags", "x", "", false},
		{"RichText/Media_CallLogRecording", "x", "", false},
		{"RichText/Media_MeetingObjects", "x", "", false},
		{"Control/Typing", "", "", false},
		{"RichText/ExtendedMarkdown", "## Resumo\n\n**Três** itens<br>- [um](https://site.example/a) e `x` &lt;b&gt;", "Resumo\n\nTrês itens\n- <https://site.example/a|um> e x &lt;b&gt;", false},
		{"RichText/ExtendedMarkdown", "<p>já em <strong>HTML</strong></p>", "já em HTML", false},
	} {
		raw := rawOf(c.content, nil)
		raw.MessageType = c.kind
		m, _, _, ok := b.translate(raw)
		if ok != (c.want != "") || !strings.Contains(m.Text, c.want) {
			t.Errorf("%s: %v %q", c.kind, ok, m.Text)
			continue
		}
		if opens := len(m.Attachments) == 1 && strings.Contains(string(m.Attachments[0].Blocks), openCard); opens != c.opens {
			t.Errorf("%s: %+v", c.kind, m.Attachments)
		}
		if md := strings.Contains(string(m.Blocks), `"markdown"`); md != (c.kind == markdownKind && !strings.HasPrefix(c.content, "<p>")) {
			t.Errorf("%s: %s", c.kind, m.Blocks)
		}
	}
}

// An agent's Markdown is shown as it was written: what it says looking like
// markup of Slack's is a text, and who it calls is called.
func TestMarkdownShown(t *testing.T) {
	b, _, _ := serveRemoteAs(t, true)
	ana := b.userID("8:orgid:ana")
	calls := `[{"@type":"http://schema.skype.com/Mention","itemid":0,"mri":"8:orgid:ana","mentionType":"person","displayName":"Ana"}]`
	const span = `<span itemscope="" itemtype="http://schema.skype.com/Mention" itemid="0">Ana</span>`
	for _, c := range []struct{ said, shown, text string }{
		{"Use `vector&lt;int&gt;` e &lt;div&gt;", "Use vector<int> e <div>", "Use vector&lt;int&gt; e &lt;div&gt;"},
		{"```\nx := List&lt;T&gt;{}\nv **não** muda\n```\nfim", "x := List<T>{}\nv **não** muda\nfim", "x := List&lt;T&gt;{}"},
		{"a &lt;!channel&gt; e &lt;@U1&gt; e &lt;https://a.example|b&gt;", "a <!channel> e <@U1> e <https://a.example|b>", "&lt;!channel&gt;"},
		{"a &amp;amp; b &lt; c", "a &amp; b < c", "a &amp;amp; b &lt; c"},
		{span + ", veja:\n- um\n- dois", "@Ana Modelo, veja:\n• um\n• dois", "<@" + ana + ">, veja:"},
		{"Oi " + span + ` e <at id="0">Ana</at> e <at id="7">Caio</at>`, "Oi @Ana Modelo e @Ana Modelo e @Caio", "Oi <@" + ana + "> e <@" + ana + "> e @Caio"},
		{`Olá, <strong>mundo</strong><br>veja <a href="https://site.example/a?b=1&amp;c=2">aqui</a>`, "Olá, mundo\nveja aqui", "Olá, mundo"},
		{"em https://site.example/x?a=1&amp;b=2 e `https://cru.example`", "em https://site.example/x?a=1&b=2 e https://cru.example", "em <https://site.example/x?a=1&amp;b=2> e https://cru.example"},
		{"&#2;0&#2; fim", " fim", "fim"},
		{"vector<int> e `List<T>` crus", "vector<int> e List<T> crus", "vector&lt;int&gt;"},
	} {
		raw := rawOf(c.said, map[string]any{"mentions": calls})
		raw.MessageType = markdownKind
		m, _, _, ok := b.translate(raw)
		if !ok {
			t.Fatalf("%s: it isn't shown", c.said)
		}
		doc := richtext.FromMessage(cardNames{b}, &slack.Message{Blocks: m.Blocks})
		if got := richtext.PlainText(doc); strings.TrimSpace(got) != strings.TrimSpace(c.shown) {
			t.Errorf("%s\n shown %q\n want  %q", c.said, got, c.shown)
		}
		if !strings.Contains(m.Text, c.text) {
			t.Errorf("%s\n text %q\n want %q", c.said, m.Text, c.text)
		}
		for _, bl := range doc.Blocks {
			for _, s := range bl.Spans {
				if s.Kind == richtext.Broadcast || s.Kind == richtext.User && s.ID != ana {
					t.Errorf("%s calls %+v", c.said, s)
				}
			}
		}
	}
}

// The links of an agent's Markdown go where it says, however it writes them.
func TestMarkdownLinks(t *testing.T) {
	b, _, _ := serveRemoteAs(t, true)
	const a = "https://site.example/a"
	for _, c := range []struct{ said, shown, to string }{
		{"Veja " + a + ".", "Veja " + a + ".", a},
		{a + ", depois " + a + "; fim", a + ", depois " + a + "; fim", a},
		{"**Link: " + a + "**", "Link: " + a, a},
		{"**" + a + "**!", a + "!", a},
		{"(em " + a + ")", "(em " + a + ")", a},
		{"(" + a + ")", "(" + a + ")", a},
		{"em https://pt.example/Go_(x).", "em https://pt.example/Go_(x).", "https://pt.example/Go_(x)"},
		{"&lt;" + a + "&gt; ok", a + " ok", a},
		{"[aqui](" + a + "). Fim", "aqui. Fim", a},
		{"[**aqui** mesmo](" + a + " \"título\")", "aqui mesmo", a},
		{"**[aqui](" + a + ")**", "aqui", a},
		{"[Go](https://pt.example/Go_(x)) e", "Go e", "https://pt.example/Go_(x)"},
		{"[a [b] c](" + a + ")", "a [b] c", a},
		{"<a href='" + a + "'>aqui</a>", "aqui", a},
		{`<a href="https://pt.example/Go_(x)">ver [1]</a>`, "ver [1]", "https://pt.example/Go_(x)"},
		{`<a href="` + a + `"><strong>aqui</strong></a>`, "aqui", a},
		{"https://site.example/a__b__c*d*e?x=1&amp;y=2", "https://site.example/a_%5Fb_%5Fc%2Ad%2Ae?x=1&y=2", "https://site.example/a_%5Fb_%5Fc%2Ad%2Ae?x=1&y=2"},
		{"`" + a + ".`", a + ".", ""},
		{"```\n[x](" + a + ")\n```", "[x](" + a + ")", ""},
		{`<a href="javascript:alert(1)">aqui</a>`, "aqui", ""},
		{"[aqui](javascript:alert(1))", "[aqui](javascript:alert(1))", ""},
		{"xhttps://site.example", "xhttps://site.example", ""},
		{"“" + a + "” —" + a, "“" + a + "” —" + a, a},
		{"https://... e https://", "https://... e https://", ""},
		{"[`file.go`](" + a + ") e `x`", "file.go e x", a},
		{"```\n[`file.go`](" + a + ")\n```", "[`file.go`](" + a + ")", ""},
		{"[`a.go`](" + a + ")[`b.go`](" + a + ")", "a.gob.go", a},
		{"[`f(x)`](https://pt.example/F_(x)) e (y)", "f(x) e (y)", "https://pt.example/F_(x)"},
		{"``[`a.go`](" + a + ")``", "``[a.go](" + a + ")``", ""},
		{"Olha![aqui](" + a + ") e ![foto](" + a + ")", "Olha!aqui e foto", a},
	} {
		raw := rawOf(c.said, nil)
		raw.MessageType = markdownKind
		m, _, _, _ := b.translate(raw)
		doc := richtext.FromMessage(cardNames{b}, &slack.Message{Blocks: m.Blocks})
		if got := strings.TrimSpace(richtext.PlainText(doc)); got != c.shown {
			t.Errorf("%s\n shown %q\n want  %q", c.said, got, c.shown)
		}
		n := 0
		for _, bl := range doc.Blocks {
			for _, s := range bl.Spans {
				if s.URL == "" {
					continue
				}
				if n++; s.URL != c.to {
					t.Errorf("%s\n goes to %q\n want    %q", c.said, s.URL, c.to)
				}
			}
		}
		if (n > 0) != (c.to != "") {
			t.Errorf("%s: %d links in %s", c.said, n, m.Blocks)
		}
	}
	calls := `[{"@type":"http://schema.skype.com/Mention","itemid":0,"mri":"8:orgid:ana","mentionType":"person","displayName":"Ana"}]`
	raw := rawOf(`[<at id="0">Ana</at> e R&amp;D &lt;x&gt;](`+a+`)`, map[string]any{"mentions": calls})
	raw.MessageType = markdownKind
	m, _, _, _ := b.translate(raw)
	if got := richtext.PlainText(richtext.FromMessage(cardNames{b}, &slack.Message{Blocks: m.Blocks})); got != "@Ana Modelo e R&D <x>" {
		t.Errorf("somebody called in a link: %q", got)
	}
	for _, much := range []string{a + strings.Repeat(")", 200_000), strings.Repeat("`x` ", 50_000), strings.Repeat("[", 200_000), strings.Repeat("["+a+"](", 5000)} {
		at := time.Now()
		markdown(much, nil)
		if d := time.Since(at); d > 2*time.Second {
			t.Errorf("%.20s… took %v", much, d)
		}
	}
	raw = rawOf("corpo", map[string]any{"subject": "R&D"})
	raw.MessageType = markdownKind
	m, _, _, _ = b.translate(raw)
	if got := richtext.PlainText(richtext.FromMessage(cardNames{b}, &slack.Message{Blocks: m.Blocks})); got != "R&D\ncorpo" {
		t.Errorf("with a subject: %q", got)
	}
}
