package teams

import (
	"strings"
	"testing"
)

const aMail = `{"from":{"name":"Ana Modelo","smtp":"ana@contoso.example"},"sender":{"name":"Robô","smtp":"robo@contoso.example"},"to":[{"name":"Projetos","smtp":"projetos@contoso.example"},{"name":"","smtp":"fora@fabrikam.example"}],"cc":[{"name":"Bia"}],"emailLink":"https://contoso.sharepoint.com/sites/p/mail.eml","totalRecipients":3}`

// An email sent to a channel is Slack's email: who it is from and to, its
// subject, and a page with its body.
func TestChannelEmail(t *testing.T) {
	picture := `<img src="https://eu-api.asm.skype.com/v1/objects/0-a/views/imgo" width="10" height="10">`
	body := `<html><head><style>p{color:red}</style></head><body><p>Bom dia &amp; obrigado</p>` + picture + `<img src="https://rastreio.example/p.gif"><script>x()</script><p>Ana</p></body></html>`
	raw := rawOf(body, map[string]any{"subject": "Proposta", "emaildetails": aMail})
	msg, _, ok := raw.message()
	if !ok || len(msg.Files) != 1 || msg.Properties.Subject != "" {
		t.Fatalf("%v %+v", ok, msg)
	}
	f := msg.Files[0]
	if f.Mode != "email" || f.Title != "Proposta" || len(f.From) != 1 || f.From[0].Name != "Ana Modelo" || len(f.To) != 2 || f.To[1].Address != "fora@fabrikam.example" || len(f.Cc) != 1 || f.Timestamp != 1700000009 || !strings.HasSuffix(f.Permalink, "mail.eml") {
		t.Errorf("%+v", f)
	}
	if h := f.SimplifiedHTML; strings.Contains(h, "rastreio") || strings.Contains(h, "<img") || strings.Contains(h, "script") || !strings.Contains(h, "Bom dia &amp; obrigado") {
		t.Errorf("page %s", h)
	}
	if f.PlainText != "Bom dia & obrigado\n\nAna" {
		t.Errorf("its lines: %q", f.PlainText)
	}
	if f.PlainText != f.PreviewPlainText || !strings.HasPrefix(f.PlainText, "Bom dia & obrigado") || strings.Contains(f.PlainText, "color") {
		t.Errorf("text %q", f.PlainText)
	}
	if !strings.Contains(msg.Content, "asm.skype.com") || strings.Contains(msg.Content, "rastreio") {
		t.Errorf("left in the message: %s", msg.Content)
	}

	b, _, _ := serveRemoteAs(t, true)
	ana := b.userID("8:orgid:ana")
	b.umu.Lock()
	u := b.users[ana]
	u.Email = "ANA@contoso.example"
	b.users[ana] = u
	b.umu.Unlock()
	m := forwardedIn(t, b, chatID, body, map[string]any{"subject": "Proposta", "emaildetails": aMail})
	if len(m.Files) != 2 || m.Text != "" {
		t.Fatalf("%q %+v", m.Text, m.Files)
	}
	for _, f := range m.Files {
		if f.Mode == "email" && (f.From[0].SlackUserID != ana || f.To[0].SlackUserID != "") {
			t.Errorf("%+v %+v", f.From, f.To)
		}
	}
	if _, _, err := edited(raw, "x", "<p>y</p>"); err == nil {
		t.Error("an email was edited")
	}

	// One that doesn't say who it is from is the post that it was.
	raw = rawOf("<p>oi</p>", map[string]any{"subject": "Proposta", "emaildetails": `{"to":[]}`})
	if msg, _, ok := raw.message(); !ok || len(msg.Files) != 0 || msg.Properties.Subject != "Proposta" || !strings.Contains(msg.Content, "oi") {
		t.Errorf("without a sender: %v %+v", ok, msg)
	}
}
