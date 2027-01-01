package teams

import (
	"context"
	"encoding/json"
	"maps"
	"strings"
	"testing"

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
