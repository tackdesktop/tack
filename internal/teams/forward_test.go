package teams

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/some-du6e/clack/internal/demo"
)

// mediaPage is a fakePage with a media service: it hands out one picture,
// and takes others.
type mediaPage struct {
	*fakePage
	picture []byte
	refuse  bool
	made    []string // the conversations pictures were made for
}

func (p *mediaPage) eval(ctx context.Context, expr string, out any) error {
	switch {
	case strings.Contains(expr, "pish/image"):
		if p.refuse {
			return json.Unmarshal([]byte(`{"results":[{"status":403,"body":null}]}`), out)
		}
		_, rest, _ := strings.Cut(expr, `"conversation":"`)
		conv, _, _ := strings.Cut(rest, `"`)
		p.made = append(p.made, conv)
		return json.Unmarshal([]byte(`{"results":[{"status":200,"body":{"id":"0-new"}}]}`), out)
	case strings.Contains(expr, "skype_token"):
		return json.Unmarshal([]byte(`{"results":[{"status":200,"body":{"base64":"`+base64.StdEncoding.EncodeToString(p.picture)+`","contentType":"image/png"}}]}`), out)
	}
	return p.fakePage.eval(ctx, expr, out)
}

// A forward takes the message's pictures, copied for the people it goes to,
// and its documents. One whose picture can't go isn't sent.
func TestForwardFiles(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	const host = "https://eu-prod.asyncgw.teams.microsoft.com/v1/objects/"
	p.set("conversations/"+chatID+"/messages", `{"messages":[
		{"id":"1700000002000","messagetype":"RichText/Html","content":"<p>veja</p><p><img src=\"`+host+`0-old/views/imgpsh_fullsize\" width=\"8\" height=\"6\"></p>","from":"8:orgid:ana","conversationLink":"https://x/conversations/`+chatID+`",
		 "properties":{"files":"[{\"id\":\"9\",\"fileName\":\"plano.pdf\",\"fileType\":\"pdf\",\"objectUrl\":\"https://contoso.sharepoint.com/sites/x/plano.pdf\"}]"}}]}`)
	var pic bytes.Buffer
	if err := png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 8, 6))); err != nil {
		t.Fatal(err)
	}
	mp := &mediaPage{fakePage: p, picture: pic.Bytes()}
	b.remote.page, b.remote.media = mp, host
	dm := b.byConv[chatID]
	call("conversations.history", "channel", dm)
	text := "<p>https://" + b.tenant.Domain + ".slack.com/archives/" + dm + "/p1700000002000000</p>"
	got, files, err := b.forwarded(context.Background(), "19:outra@thread.v2", text)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "/v1/objects/0-new/") || strings.Contains(got, "0-old") || strings.Index(got, "<img") < strings.Index(got, "</blockquote>") {
		t.Errorf("the picture: %s", got)
	}
	if len(mp.made) != 1 || mp.made[0] != "19:outra@thread.v2" {
		t.Errorf("made for %v", mp.made)
	}
	if !strings.Contains(files, `"fileName":"plano.pdf"`) || !strings.Contains(files, "contoso.sharepoint.com/sites/x/plano.pdf") {
		t.Errorf("the document: %s", files)
	}
	mp.refuse = true
	if _, _, err := b.forwarded(context.Background(), "19:outra@thread.v2", text); err == nil {
		t.Error("forwarded without its picture")
	}
}

func TestJoinFiles(t *testing.T) {
	for _, c := range [][3]string{{"", "", ""}, {`[1]`, "", `[1]`}, {"", `[2]`, `[2]`}, {`[1]`, `[2,3]`, `[1,2,3]`}} {
		if got := joinFiles(c[0], c[1]); got != c[2] {
			t.Errorf("%q + %q = %q", c[0], c[1], got)
		}
	}
	a := []demo.Upload{{Name: "a", Data: []byte("1")}}
	if sumOf("x", a) == sumOf("y", a) || sumOf("x", a) == sumOf("x", []demo.Upload{{Name: "a", Data: []byte("2")}}) || sumOf("x", a) != sumOf("x", a) {
		t.Error("sumOf")
	}
}
