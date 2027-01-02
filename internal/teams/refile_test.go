package teams

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strconv"
	"strings"
	"testing"

	"github.com/some-du6e/clack/internal/slack"
)

// uploaded is a file as the message field sends it ahead of a message.
func uploaded(t *testing.T, call func(string, ...string) map[string]any, name, mime string, data []byte) string {
	t.Helper()
	r := call("files.getUploadURL", "filename", name, "length", strconv.Itoa(len(data)))
	id, _ := r["file"].(string)
	var form bytes.Buffer
	m := multipart.NewWriter(&form)
	part, _ := m.CreatePart(textproto.MIMEHeader{"Content-Disposition": {`form-data; name="file"; filename="` + name + `"`}, "Content-Type": {mime}})
	_, _ = part.Write(data)
	m.Close()
	res, err := http.Post(r["upload_url"].(string), m.FormDataContentType(), &form)
	if err != nil || res.StatusCode != 200 {
		t.Fatal(err, res)
	}
	res.Body.Close()
	call("files.completeUpload", "files", `[{"id":"`+id+`","title":"`+name+`"}]`)
	return id
}

// An edit takes files out of a message, puts others in and changes their order, and what
// the viewer hasn't seen of it stays.
func TestEditFiles(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	ch := b.byConv[chatID]
	const id, ts = "1700000001000", "1700000001.000000"
	pic := func(n string) string {
		return `<p><img itemtype="http://schema.skype.com/AMSImage" src="https://eu-api.asm.skype.com/v1/objects/0-eu-` + n + `/views/imgo" width="90" height="160"/></p>`
	}
	doc := func(name string) string {
		return `{"id":"` + name + `","fileName":"` + name + `","fileType":"docx","unknown":7,"fileInfo":{"fileUrl":"` + docs + name + `"}}`
	}
	message := func(text string, pics []string, files ...string) string {
		raw, _ := json.Marshal(obj{"id": id, "messagetype": "RichText/Html", "content": text + strings.Join(pics, ""), "from": "https://x/v1/users/ME/contacts/8:orgid:me", "conversationLink": "https://x/v1/users/ME/conversations/" + chatID,
			"properties": obj{"files": "[" + strings.Join(files, ",") + "]", "importance": "high"}})
		return string(raw)
	}
	p.set("conversations/"+chatID+"/messages", `{"messages":[`+message("<p>segue</p>", []string{pic("a"), pic("b")}, doc("um.docx"), doc("dois.docx"))+`]}`)
	call("conversations.history", "channel", ch)
	m, _ := b.sess.World.Message(ch, ts)
	if len(m.Files) != 4 {
		t.Fatalf("the message has %d files", len(m.Files))
	}
	a, z, one, two := m.Files[0].ID, m.Files[1].ID, m.Files[2].ID, m.Files[3].ID

	// since then another device put a document and a picture in it
	p.set("conversations/"+chatID+"/messages/"+id+"?", message("<p>segue</p>", []string{pic("a"), pic("b"), pic("c")}, doc("um.docx"), doc("dois.docx"), doc("novo.docx")))
	p.mu.Lock()
	refuse := true
	p.hook = func(method, u, _ string, _ bool) (int, string) {
		switch {
		case strings.HasSuffix(u, "/createUploadSession"):
			return 200, `{"uploadUrl":"https://contoso-my.sharepoint.com/up"}`
		case strings.HasSuffix(u, "/invite"):
			return 200, `{}`
		case method == "PUT" && strings.HasSuffix(u, "/messages/"+id):
			if refuse {
				return 403, ""
			}
			return 200, `null`
		}
		return 0, ""
	}
	p.mu.Unlock()
	sent := func() (string, string, map[string]any) {
		t.Helper()
		var body struct {
			Content    string
			Properties map[string]any
		}
		if err := json.Unmarshal([]byte(p.lastOf("PUT", "/messages/"+id)), &body); err != nil {
			t.Fatal(err)
		}
		files, _ := body.Properties["files"].(string)
		return body.Content, files, body.Properties
	}
	const text = `[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"agora sim"}]}]}]`
	save := func(blocks string, ids ...string) map[string]any {
		return call("chat.update", "channel", ch, "ts", ts, "text", "", "blocks", blocks, "file_ids", strings.Join(ids, ","))
	}

	if r := save(text, two, a); r["ok"] != false {
		t.Error("one that Teams refused was saved")
	}
	if m, _ := b.sess.World.Message(ch, ts); len(m.Files) != 4 || m.Edited != nil {
		t.Errorf("refused, it has %d files here", len(m.Files))
	}
	p.mu.Lock()
	refuse = false
	p.mu.Unlock()
	extra := uploaded(t, call, "extra.pdf", "application/pdf", []byte("%PDF-1.4"))
	if r := save(text, z, two, extra, a, one); r["ok"] != true {
		t.Fatalf("%v", r)
	}
	content, files, props := sent()
	if at := []int{strings.Index(content, "agora sim"), strings.Index(content, "0-eu-b/"), strings.Index(content, "0-eu-a/"), strings.Index(content, "0-eu-c/")}; at[0] < 0 || at[1] < at[0] || at[2] < at[1] || at[3] < at[2] {
		t.Errorf("the pictures went as %q", content)
	}
	var names []string
	var list []struct {
		FileName string
		Unknown  int
	}
	if err := json.Unmarshal([]byte(files), &list); err != nil {
		t.Fatal(err, files)
	}
	for _, f := range list {
		names = append(names, f.FileName)
	}
	if got := strings.Join(names, " "); got != "dois.docx Video.mp4 um.docx novo.docx" || list[0].Unknown != 7 { // the fake drive calls them all Video.mp4
		t.Errorf("the documents went as %q: %s", got, files)
	}
	if props["importance"] != "high" {
		t.Errorf("the rest of it: %v", props)
	}
	m, _ = b.sess.World.Message(ch, ts)
	if len(m.Files) != 7 || m.Files[0].ID != z || m.Files[1].ID != a || m.Files[3].Name != "dois.docx" || m.Edited == nil || !strings.Contains(string(m.Blocks), "agora sim") {
		t.Errorf("here it is %+v", m)
	}

	// what stays is in its place, and an emptied text leaves the files
	p.set("conversations/"+chatID+"/messages/"+id+"?", message("<p>agora sim</p>", []string{pic("b"), pic("a")}))
	if r := save("", a); r["ok"] != true {
		t.Fatalf("with no text: %v", r)
	}
	if content, files, _ := sent(); content != pic("a") || files != "[]" && files != "" {
		t.Errorf("with no text it went as %q, %q", content, files)
	}
	p.set("conversations/"+chatID+"/messages/"+id+"?", message("", []string{pic("a")}))
	if r := call("chat.update", "channel", ch, "ts", ts, "text", ""); r["ok"] != true {
		t.Errorf("its text taken out: %v", r)
	}
	if content, _, _ := sent(); content != pic("a") {
		t.Errorf("its text taken out, it went as %q", content)
	}

	// the last one left meanwhile: a blank message isn't sent
	asked := p.count("PUT")
	p.set("conversations/"+chatID+"/messages/"+id+"?", message("", nil))
	if r := save("", a); r["ok"] != false || p.count("PUT") != asked {
		t.Errorf("a blank message was sent: %v", r)
	}
	if r := save("", ""); r["ok"] != false {
		t.Error("nothing at all was saved")
	}
	if r := save(text, "F0NADA"); r["error"] != "file_not_found" {
		t.Errorf("a file nobody knows: %v", r)
	}
}

// Pictures and documents keep to their own order, whatever is between them.
func TestRefilingPlaces(t *testing.T) {
	r := &refiling{shown: []slack.File{{ID: "a"}, {ID: "b"}, {ID: "c"}}, files: []refiled{{own: slack.File{ID: "c"}}, {picture: "novo"}, {own: slack.File{ID: "x"}}, {own: slack.File{ID: "a"}}, {own: slack.File{ID: "a"}}}}
	has := []string{"a", "b", "c", "d"}
	got := r.place(has, func(i int, f slack.File) bool { return has[i] == f.ID }, func(f refiled) []string {
		if f.picture == "" {
			return nil
		}
		return []string{f.picture}
	})
	if strings.Join(got, " ") != "c novo a d" {
		t.Errorf("%q", got)
	}
}
