package teams

import (
	"encoding/json"
	"strings"
	"sync"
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

// A message that was plain text reads the same after it is sent again as HTML,
// and one of a kind of its own isn't sent again at all.
func TestTakeFileFromText(t *testing.T) {
	const id, ts = "1700000001000", "1700000001.000000"
	const text = "se a < b && b > c\nusa <b> & </b>"
	for kind, want := range map[string]string{
		"Text":                       "se a &lt; b &amp;&amp; b &gt; c<br>usa &lt;b&gt; &amp; &lt;/b&gt;",
		"RichText/Html":              text,
		"RichText/Media_GenericFile": "",
		"RichText/Media_Card":        "",
	} {
		old := rawMessage{ID: id, MessageType: kind, Content: text, Properties: map[string]json.RawMessage{
			"files": json.RawMessage(`"[{\"fileName\":\"a.docx\",\"fileType\":\"docx\",\"fileInfo\":{\"fileUrl\":\"` + docs + `a.docx\"}}]"`)}}
		fs := filesOf(old)
		if len(fs) != 1 {
			t.Fatalf("%s: %+v", kind, fs)
		}
		got, _, err := without(old, fs[0])
		if got != want || (err != nil) != (want == "") {
			t.Errorf("%s: %q, %v", kind, got, err)
		}
		if _, _, err := edited(old, "", "<p>agora</p>"); (err != nil) != (want == "") {
			t.Errorf("%s edited: %v", kind, err)
		}
	}
}

// Two files taken out at the same time are both out: the second reads the
// message after the first is done.
func TestTakeFilesAtOnce(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	ch := b.byConv[chatID]
	const id, ts = "1700000001000", "1700000001.000000"
	one := func(n string) string {
		return `{"id":"` + n + `","fileName":"` + n + `.docx","fileType":"docx","fileInfo":{"fileUrl":"` + docs + n + `.docx"}}`
	}
	now := "[" + one("a") + "," + one("b") + "," + one("c") + "]" // under p.mu
	message := func() string {
		raw, _ := json.Marshal(obj{"id": id, "messagetype": "RichText/Html", "content": "<p>x</p>", "from": "https://x/v1/users/ME/contacts/8:orgid:me", "conversationLink": "https://x/v1/users/ME/conversations/" + chatID,
			"properties": obj{"files": now}})
		return string(raw)
	}
	p.set("conversations/"+chatID+"/messages", `{"messages":[`+message()+`]}`)
	call("conversations.history", "channel", ch)
	m, ok := b.sess.World.Message(ch, ts)
	if !ok || len(m.Files) != 3 {
		t.Fatalf("the message: %v %+v", ok, m.Files)
	}
	p.mu.Lock()
	p.hook = func(method, u, body string, fresh bool) (int, string) {
		switch {
		case !strings.Contains(u, "/messages/"+id):
			return 0, ""
		case method == "PUT":
			var v struct{ Properties map[string]string }
			_ = json.Unmarshal([]byte(body), &v)
			now = v.Properties["files"]
			return 200, "null"
		}
		return 200, message()
	}
	p.mu.Unlock()
	var wg sync.WaitGroup
	for _, f := range m.Files[:2] {
		wg.Add(1)
		go func() {
			defer wg.Done()
			call("chat.removeFile", "channel", ch, "ts", ts, "file", f.ID)
		}()
	}
	wg.Wait()
	p.mu.Lock()
	defer p.mu.Unlock()
	if n := strings.Count(now, "fileName"); n != 1 {
		t.Errorf("Teams has %d files", n)
	}
	if here, _ := b.sess.World.Message(ch, ts); len(here.Files) != 1 {
		t.Errorf("%d files here", len(here.Files))
	}
}
