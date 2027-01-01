package teams

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/some-du6e/clack/internal/slack"
)

const (
	clipIn = "https://eu-api.asm.skype.com/v1/objects/0-eu-d1-clip/views/video"
	clipOf = `<p>veja</p><video src="` + clipIn + `" itemscope="" itemtype="http://schema.skype.com/AMSVideo" data-duration="PT1M5S" width="720" height="1280">Video-Clip</video>`
)

// A clip recorded in Teams plays in the message, as Slack's do, and its text for
// who can't play it isn't shown.
func TestVideoClip(t *testing.T) {
	b, _, _ := serveRemoteAs(t, true)
	m, _, _, ok := b.translate(rawOf(clipOf, nil))
	if !ok || m.Text != "veja" || len(m.Files) != 1 {
		t.Fatalf("%v %q %+v", ok, m.Text, m.Files)
	}
	f := m.Files[0]
	if !slack.FileIsPlayableVideo(&f) || f.MP4 != clipIn || f.DurationMS != 65000 || f.OriginalW != 720 || f.OriginalH != 1280 || !strings.HasPrefix(f.ThumbVideo, b.base+"img/teams/media/") {
		t.Errorf("%+v", f)
	}
	if at := b.pics[strings.TrimPrefix(f.ThumbVideo, b.base+"img/teams/media/")]; at != strings.TrimSuffix(clipIn, "video")+"thumbnail" {
		t.Errorf("its picture is at %s", at)
	}
	for _, other := range []string{
		strings.Replace(clipOf, "https://eu-api.asm.skype.com", "https://evil.example", 1),
		strings.Replace(clipOf, "AMSVideo", "Other", 1),
		strings.Replace(clipOf, "views/video", "views/video/../x", 1),
	} {
		if m, _, _, _ := b.translate(rawOf(other, nil)); len(m.Files) != 0 || !strings.Contains(m.Text, "🎬") {
			t.Errorf("%s: %q %+v", other, m.Text, m.Files)
		}
	}

	// an edit keeps it, and it can be taken out
	old := rawMessage{ID: "1700000001000", MessageType: "RichText/Html", Content: clipOf + "<p>fim</p>"}
	if got, _, err := edited(old, "<p>veja</p><p>fim</p>", "<p>agora</p>"); err != nil || !strings.HasPrefix(got, "<p>agora</p>") || strings.Count(got, "<video") != 1 || !strings.Contains(got, clipIn) {
		t.Errorf("edited: %q %v", got, err)
	}
	f.ID = slackID("F", old.ID+clipIn)
	if got, _, err := without(old, f); err != nil || got != "<p>veja</p><p>fim</p>" {
		t.Errorf("without it: %q %v", got, err)
	}
}

// What plays is read a piece at a time, from where it is asked, or whole when
// the service gives no pieces.
func TestClipFrom(t *testing.T) {
	b, p, _ := serveRemoteAs(t, true)
	data := bytes.Repeat([]byte("0123456789"), 234) // 2340 bytes: three pieces
	ask := func(off int64) ([]byte, slack.RangeInfo, error) {
		t.Helper()
		body, info, err := b.DocumentFrom(context.Background(), clipIn, off)
		if err != nil {
			return nil, info, err
		}
		defer body.Close()
		got, err := io.ReadAll(body)
		return got, info, err
	}
	if _, _, err := ask(0); !isStatus(err, 404) {
		t.Errorf("one that is gone: %v", err)
	}
	p.mu.Lock()
	p.clip = data
	p.mu.Unlock()
	for _, off := range []int64{0, 7, 2000, 2339} {
		n := p.count("CLIP ")
		got, info, err := ask(off)
		if err != nil || !bytes.Equal(got, data[off:]) || info.Status != http.StatusPartialContent || info.Start != off || info.Total != 2340 || !info.Seekable {
			t.Errorf("from %d: %d bytes, %+v, %v", off, len(got), info, err)
		}
		if asked := p.count("CLIP ") - n; asked != (len(data)-int(off)+999)/1000 {
			t.Errorf("from %d: asked %d times", off, asked)
		}
	}
	if _, _, err := ask(2340); !isStatus(err, 416) {
		t.Errorf("past its end: %v", err)
	}
	p.mu.Lock()
	p.clipWhole = true
	p.mu.Unlock()
	if got, info, err := ask(2000); err != nil || !bytes.Equal(got, data) || info.Status != http.StatusOK || info.Start != 0 || info.Total != 2340 || info.Seekable {
		t.Errorf("whole: %d bytes, %+v, %v", len(got), info, err)
	}

	// closing it stops what is being read
	p.mu.Lock()
	p.clipWhole = false
	p.mu.Unlock()
	body, _, err := b.DocumentFrom(context.Background(), clipIn, 0)
	if err != nil {
		t.Fatal(err)
	}
	body.Close()
	if _, err := io.ReadAll(body); err == nil {
		t.Error("read after it was closed")
	}
	if isClip("https://eu-api.asm.skype.com/v1/objects/0-a/views/imgo") || isClip("http://eu-api.asm.skype.com/v1/objects/0-a/views/video") || isClip("https://eu-api.asm.skype.com:8443/v1/objects/0-a/views/video") {
		t.Error("an address that isn't a clip's")
	}
}

// A voice message of the phone is a card of sound: it plays as Slack's clips do,
// and one that isn't where it can be read opens in Teams.
func TestVoiceMessage(t *testing.T) {
	b, _, _ := serveRemoteAs(t, true)
	card := func(content string) map[string]any {
		raw, _ := json.Marshal([]obj{{"contentType": "application/vnd.microsoft.card.audio", "content": content}})
		return map[string]any{"cards": string(raw)}
	}
	const sound = "https://eu-api.asm.skype.com/v1/objects/0-eu-d1-voz/views/audio"
	m, _, _, ok := b.translate(rawOf("", card(`{"duration":"PT12.4S","media":[{"url":"`+sound+`"}]}`)))
	if !ok || m.Text != "" || len(m.Files) != 1 || len(m.Attachments) != 0 {
		t.Fatalf("%v %q %+v %+v", ok, m.Text, m.Files, m.Attachments)
	}
	if f := m.Files[0]; f.Subtype != "slack_audio" || f.AAC != sound || f.DurationMS != 12000 || f.Mode != "hosted" {
		t.Errorf("%+v", f)
	}
	for _, c := range []string{`{"duration":"PT3S","media":[{"url":"https://evil.example/a.m4a"}]}`, `{"media":[]}`, `{}`} {
		m, _, _, ok := b.translate(rawOf("", card(c)))
		if !ok || !strings.Contains(m.Text, "🎤") || len(m.Files) != 0 || len(m.Attachments) != 1 || !strings.Contains(string(m.Attachments[0].Blocks), openCard) {
			t.Errorf("%s: %q %+v", c, m.Text, m.Attachments)
		}
	}
	if got := strings.Join(keysOf(json.RawMessage(`"{\"a\":{\"b\":\"segredo\"},\"c\":[{\"d\":1}]}"`)), " "); got != "a a.b c c.d" {
		t.Errorf("how it is made: %q", got)
	}
}

// What the former Teams and a channel's announcements have is said, and not
// "a card: open in Teams".
func TestTeamsOwnCards(t *testing.T) {
	b, _, _ := serveRemoteAs(t, true)
	show := func(content, title, kind string, card obj) slack.Message {
		t.Helper()
		in, _ := json.Marshal(card)
		raw, _ := json.Marshal([]obj{{"contentType": kind, "content": string(in)}})
		m, _, _, ok := b.translate(rawOf(content, map[string]any{"cards": string(raw), "title": title, "subject": "Sub"}))
		if !ok {
			t.Fatal(kind + " isn't shown")
		}
		return m
	}
	m := show("<p>texto</p>", "Novidade & cia", bannerCard, obj{"colorTheme": "blue", "imageData": obj{"origImage": obj{"src": clipIn}, "croppedImage": obj{"src": "https://eu-api.asm.skype.com/v1/objects/0-eu-d1/views/imgo", "imageWidth": 878, "imageHeight": 244, "imageAltText": "Faixa"}}})
	if !strings.Contains(string(m.Blocks), `"level":1,"type":"rich_text_header"`) || m.Text != "Novidade &amp; cia\nSub\ntexto" {
		t.Errorf("an announcement: %q %s", m.Text, m.Blocks)
	}
	if len(m.Attachments) != 1 || !strings.HasPrefix(m.Attachments[0].ImageURL, b.base+"img/teams/media/") || m.Attachments[0].ImageWidth != 878 || m.Attachments[0].Fallback != "Faixa" {
		t.Errorf("its picture: %+v", m.Attachments)
	}
	if m = show("<p>texto</p>", "Só cor", bannerCard, obj{"colorTheme": "blue"}); len(m.Attachments) != 0 || !strings.Contains(m.Text, "Só cor") {
		t.Errorf("with no picture: %q %+v", m.Text, m.Attachments)
	}
	m = show("", "", snippetCard, obj{"name": "consulta.sql", "language": "SQL", "lines": 12, "amsReferenceId": "0-a"})
	if len(m.Attachments) != 1 || !strings.Contains(m.Attachments[0].Title, "consulta.sql") || !strings.Contains(m.Attachments[0].Text, "SQL · 12 linhas") || !strings.Contains(string(m.Attachments[0].Blocks), openCard) || strings.Contains(m.Text, "cartão") {
		t.Errorf("code: %q %+v", m.Text, m.Attachments)
	}
	const loop = "https://contoso.sharepoint.com/:fl:/g/x?e=1&nav=2"
	if m = show("", "", loopCard, obj{"componentUrl": loop}); len(m.Attachments) != 1 || !strings.Contains(m.Attachments[0].Text+string(m.Attachments[0].Blocks), "contoso.sharepoint.com") {
		t.Errorf("a Loop component: %q %+v", m.Text, m.Attachments)
	}
	if m = show(`<p><a href="https://contoso.sharepoint.com/:fl:/g/x?e=1&amp;nav=2">Lista</a></p>`, "", loopCard, obj{"componentUrl": loop}); len(m.Attachments) != 0 || !strings.Contains(m.Text, "Lista") {
		t.Errorf("one whose link is in the text: %q %+v", m.Text, m.Attachments)
	}

	// an edit would leave them out
	for _, kind := range []string{bannerCard, snippetCard, audioCard, loopCard} {
		old := rawMessage{MessageType: "RichText/Html", Content: "<p>x</p>", Properties: map[string]json.RawMessage{"cards": json.RawMessage(`"[{\"contentType\":\"` + kind + `\",\"content\":{}}]"`)}}
		if _, _, err := edited(old, "", "<p>y</p>"); err == nil {
			t.Errorf("%s can be edited", kind)
		}
	}
}
