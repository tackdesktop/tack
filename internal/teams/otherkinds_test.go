package teams

import (
	"strings"
	"testing"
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
		{"RichText/ExtendedMarkdown", "## Resumo\n\n**Três** itens<br>- [um](https://site.example/a) e `x` &lt;b&gt;", "Resumo\n\nTrês itens\n- um e x &lt;b&gt;", false},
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
