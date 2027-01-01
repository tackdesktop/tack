package teams

import (
	"encoding/json"
	"strings"
	"testing"
)

// A file taken out of one's message leaves the others, the text and the rest of
// it as they are in Teams now.
func TestTakeFile(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	ch := b.byConv[chatID]
	const id, ts = "1700000001000", "1700000001.000000"
	const picture = "https://eu-api.asm.skype.com/v1/objects/0-eu-d1/views/imgo"
	const text = `<p>segue &amp; <b>confere</b></p>`
	const img = `<p><img itemtype="http://schema.skype.com/AMSImage" src="` + picture + `" width="90" height="160"></p>`
	one := func(n, name string) string {
		return `{"id":"` + n + `","fileName":"` + name + `","fileType":"docx","unknown":7,"fileInfo":{"fileUrl":"` + docs + name + `"}}`
	}
	// as Teams has it: another left the list since the viewer read it
	message := func(files ...string) string {
		raw, _ := json.Marshal(obj{"id": id, "messagetype": "RichText/Html", "content": text + img, "from": "https://x/v1/users/ME/contacts/8:orgid:me", "conversationLink": "https://x/v1/users/ME/conversations/" + chatID,
			"properties": obj{"files": "[" + strings.Join(files, ",") + "]", "links": "[7]", "subject": "Título", "importance": "high"}})
		return string(raw)
	}
	p.set("conversations/"+chatID+"/messages", `{"messages":[`+message(one("1", "a.docx"), one("2", "b.docx"), one("3", "c.docx"))+`]}`)
	call("conversations.history", "channel", ch)
	m, ok := b.sess.World.Message(ch, ts)
	if !ok || len(m.Files) != 4 {
		t.Fatalf("the message: %v %+v", ok, m.Files)
	}
	ids := map[string]string{}
	for _, f := range m.Files {
		ids[f.Name] = f.ID
	}
	now := message(one("2", "b.docx"), one("3", "c.docx"))
	p.set("conversations/"+chatID+"/messages/"+id+"?", now)
	sent := func() (string, map[string]any) {
		t.Helper()
		var body struct {
			Content    string
			Properties map[string]any
		}
		p.mu.Lock()
		last := p.sent[len(p.sent)-1]
		p.mu.Unlock()
		if err := json.Unmarshal([]byte(last), &body); err != nil {
			t.Fatal(err)
		}
		return body.Content, body.Properties
	}

	if r := call("chat.removeFile", "channel", ch, "ts", ts, "file", ids["c.docx"]); r["ok"] != false {
		t.Error("one Teams refused left")
	}
	p.set("PUT conversations/"+chatID+"/messages/"+id, `null`)
	if r := call("chat.removeFile", "channel", ch, "ts", ts, "file", ids["c.docx"]); r["ok"] != true {
		t.Fatalf("%v", r)
	}
	content, props := sent()
	if props["files"] != "["+one("2", "b.docx")+"]" || props["links"] != "[7]" || props["subject"] != "Título" || props["importance"] != "high" || content != text+img {
		t.Errorf("sent %q %v", content, props)
	}
	if m, _ := b.sess.World.Message(ch, ts); len(m.Files) != 3 {
		t.Errorf("%d files here", len(m.Files))
	}
	if r := call("chat.removeFile", "channel", ch, "ts", ts, "file", ids["imagem.png"]); r["ok"] != true {
		t.Fatalf("the picture: %v", r)
	}
	if content, props := sent(); content != text || !strings.Contains(props["files"].(string), "c.docx") {
		t.Errorf("the picture: %q %v", content, props)
	}
	if r := call("chat.removeFile", "channel", ch, "ts", ts, "file", ids["a.docx"]); r["ok"] != false {
		t.Error("one that isn't there any more was taken out")
	}
}
