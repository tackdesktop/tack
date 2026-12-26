package teams

import (
	"strings"
	"testing"

	"github.com/some-du6e/clack/internal/demo"
)

func TestNewChatIsBornWithItsFirstMessage(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	p.mu.Lock()
	p.answer["graph.microsoft.com/v1.0/users"] = `{"value":[{"id":"zoe","displayName":"Zoé Rascunho","mail":"zoe@contoso.example","jobTitle":"Dev"}]}`
	p.answer["POST /v1/threads"] = `{"id":"19:me_zoe@unq.gbl.spaces"}`
	p.answer["POST 19:me_zoe@unq.gbl.spaces/messages"] = `{"OriginalArrivalTime":1700000100000}`
	p.mu.Unlock()
	asked := func(part string) (n int) {
		p.mu.Lock()
		defer p.mu.Unlock()
		for _, a := range p.asked {
			if strings.Contains(a, part) {
				n++
			}
		}
		return n
	}
	b.FindPeople("zoé")
	b.FindPeople("zoé")
	if n := asked("v1.0/users"); n != 1 {
		t.Errorf("%d lookups", n)
	}
	zoe := b.userID("8:orgid:zoe")
	res := call("conversations.open", "users", zoe)
	c, _ := res["channel"].(map[string]any)
	ch, _ := c["id"].(string)
	if ch == "" || c["user"] != zoe {
		t.Fatalf("%v", res)
	}
	if asked("/v1/threads") != 0 {
		t.Error("an empty chat was created")
	}
	for range 2 {
		if r := call("chat.postMessage", "channel", ch, "text", "oi"); r["ok"] != true {
			t.Fatalf("%v", r)
		}
	}
	if n := asked("/v1/threads"); n != 1 {
		t.Errorf("created %d times", n)
	}
	// someone the viewer talks to already: the same chat
	if r := call("conversations.open", "users", b.userID("8:orgid:ana")); r["channel"].(map[string]any)["id"] != b.byConv[chatID] {
		t.Errorf("%v", r)
	}
}

func TestDocument(t *testing.T) {
	d := document{Name: "Plano Q3.DOCX", URL: "https://contoso-my.sharepoint.com/personal/ann_contoso_com/Documents/Plano.DOCX", UID: "u"}
	p := d.property()
	if p["baseUrl"] != "https://contoso-my.sharepoint.com/personal/ann_contoso_com/" || p["fileType"] != "docx" {
		t.Errorf("%v", p)
	}
	for in, want := range map[string]string{` a/b:c?.txt. `: "a_b_c_.txt", "50% #1.pdf": "50_ _1.pdf"} {
		if got := safeFileName(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	if safeFileName("...") == "" {
		t.Error("empty name")
	}
}

func TestAllowedGraph(t *testing.T) {
	up := graph + "/me/drive/root:/Microsoft%20Teams%20Chat%20Files/a.pdf:/createUploadSession"
	for _, c := range []struct {
		method, url string
		write, want bool
	}{
		{"GET", graph + "/users?$top=5", false, true},
		{"GET", graph + "/me/messages", true, false},
		{"POST", up, false, false},
		{"POST", up, true, true},
		{"POST", graph + "/drives/d/items/i/invite", true, true},
		{"POST", graph + "/me/sendMail", true, false},
		{"DELETE", graph + "/drives/d/items/i", true, false},
		{"POST", "https://graph.microsoft.com.evil.example/v1.0/drives/d/items/i/invite", true, false},
		{"GET", graph + "/users/../me/messages", true, false},
	} {
		if got := allowedGraph(c.method, c.url, c.write); got != c.want {
			t.Errorf("%s %s write=%v: %v", c.method, c.url, c.write, got)
		}
	}
	for u, want := range map[string]bool{"https://contoso-my.sharepoint.com/x": true, "https://evil.example/x": false, "http://contoso.sharepoint.com/x": false} {
		if uploadHost(u) != want {
			t.Error(u)
		}
	}
	_ = demo.SelfID
}
