package teams

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestPictureAt(t *testing.T) {
	own := "https://eu-prod.asyncgw.teams.microsoft.com/v1/objects/0-a/views/imgo"
	for src, want := range map[string]string{
		own:                               own,
		"https://media.example/a.gif?x=1": pictureProxy + url.QueryEscape("https://media.example/a.gif?x=1"),
		"data:image/png;base64,AAAA":      "data:image/png;base64,AAAA",
		"http://media.example/a.gif":      "",
		"https://u:p@media.example/a":     "",
		"https://localhost/a.png":         "",
		"file:///etc/passwd":              "",
		"https://eu-prod.asyncgw.teams.microsoft.com/v1/users/ME": "",
		"": "",
	} {
		got := pictureAt(src)
		if got != want {
			t.Errorf("%s comes from %q", src, got)
		}
		if strings.HasPrefix(got, "https:") && !allowedMedia(got) {
			t.Errorf("%s would be refused", got)
		}
	}
}

// The pictures of a card show, the small ones beside the text.
func TestCardPictures(t *testing.T) {
	b, p, _ := serveRemote(t)
	png := base64.StdEncoding.EncodeToString([]byte("png"))
	ch, ts, _ := cardIn(t, b, p, map[string]any{"type": "AdaptiveCard", "body": []any{
		map[string]any{"type": "ColumnSet", "columns": []any{
			map[string]any{"type": "Column", "items": []any{map[string]any{"type": "Image", "url": "https://site.example/icone.png", "size": "Small", "altText": "ícone"}}},
			map[string]any{"type": "Column", "items": []any{map[string]any{"type": "TextBlock", "text": "Olá", "weight": "Bolder"}}}}},
		map[string]any{"type": "Image", "url": "data:image/png;base64," + png},
		map[string]any{"type": "Image", "url": "http://site.example/aberto.png"}}})
	m, _ := b.sess.World.Message(ch, ts)
	var blocks []map[string]any
	if err := json.Unmarshal(m.Attachments[0].Blocks, &blocks); err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 2 || blocks[0]["type"] != "section" || blocks[1]["type"] != "image" {
		t.Fatalf("blocks: %s", m.Attachments[0].Blocks)
	}
	icon, _ := blocks[0]["accessory"].(map[string]any)
	if icon["alt_text"] != "ícone" || !strings.HasPrefix(icon["image_url"].(string), b.base+"img/teams/media/") {
		t.Errorf("the small one: %v", icon)
	}
	key := strings.TrimPrefix(blocks[1]["image_url"].(string), b.base+"img/teams/media/")
	if data, kind, ok := b.media(key); !ok || string(data) != "png" || kind != "image/png" {
		t.Errorf("the one in the card: %q %s %v", data, kind, ok)
	}
}

// A GIF shows as a picture, not as a link; an emoji stays one.
func TestPictureFromAnotherSite(t *testing.T) {
	b, _, _ := serveRemote(t)
	content := `<p>olha<img alt="gato" src="https://media.example/gato.gif" itemtype="http://schema.skype.com/Giphy"><img alt="😀" itemtype="http://schema.skype.com/Emoji" src="https://cdn.example/e.png"></p>`
	if fs := b.pictures("1", content); len(fs) != 1 {
		t.Fatalf("%d pictures", len(fs))
	}
	m, ok, err := b.message(Message{ID: "1700000100000", From: "8:orgid:ana", MessageType: "RichText/Html", Content: content})
	if err != nil || !ok || len(m.Files) != 1 || strings.Contains(m.Text, "gato") {
		t.Errorf("%v %+v", err, m)
	}
	if !outsidePicture(content) || outsidePicture(`<p><img alt="😀" itemtype="http://schema.skype.com/Emoji" src="https://cdn.example/e.png"></p>`) {
		t.Error("an edit would lose the GIF, or an emoji stops edits")
	}
	quote := `<blockquote><p><img alt="gato" src="https://media.example/gato.gif"></p></blockquote><p>sim</p>`
	if m, _, _ := b.message(Message{ID: "1700000100000", From: "8:orgid:ana", MessageType: "RichText/Html", Content: quote}); len(m.Files) != 0 || !strings.Contains(m.Text, "gato") {
		t.Errorf("a quoted picture: %+v", m)
	}
}

func TestBotPicture(t *testing.T) {
	b, p, _ := serveRemote(t)
	u := User{MRI: "28:" + botID, Name: "Alarmes"}
	id := b.userID(u.MRI)
	b.umu.Lock()
	b.users[id] = u
	b.umu.Unlock()
	p.set("POST includeBots=true", `{"value":[{"mri":"28:`+botID+`","type":"BOT","imageUri":"https://cdn.example/icone.png"}]}`)
	_ = b.photo(id)
	if p.count("includeBots=true") != 1 {
		t.Errorf("asked %v", p.asked)
	}
	p.set("POST includeBots=true", `{"value":[{"mri":"28:`+botID+`","type":"BOT","imageUri":"http://www.contoso.com/"}]}`)
	b.photos = map[string]*photoSlot{}
	if b.photo(id) != nil || !b.photos[id].done {
		t.Error("an app without an icon is asked for again and again")
	}
}

// A picture shows light in its conversation, and opens as it was sent.
func TestPictureOpensWhole(t *testing.T) {
	b, p, _ := serveRemote(t)
	const at = "https://eu-prod.asyncgw.teams.microsoft.com/v1/objects/0-a/views/"
	wide := func(w int) []byte {
		var buf bytes.Buffer
		if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, 2))); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	p.files = map[string][]byte{at + "imgo": wide(4), at + "imgpsh_fullsize_anim": wide(16)}
	fs := b.pictures("1", `<p><img src="`+at+`imgo" width="1621" height="708"></p>`)
	if len(fs) != 1 {
		t.Fatalf("%d files", len(fs))
	}
	get := func(u string) int { // how wide it is
		res, err := http.Get(u)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		cfg, _, err := image.DecodeConfig(res.Body)
		if err != nil {
			t.Errorf("%s: %d %v", u, res.StatusCode, err)
		}
		return cfg.Width
	}
	f := fs[0]
	if s := get(f.Thumb720); s != 4 {
		t.Errorf("in the conversation: %d", s)
	}
	if s := get(f.URLPrivate); s != 16 || f.URLPrivateDownload != f.URLPrivate {
		t.Errorf("opened: %d", s)
	}
	for src, want := range map[string]string{at + "imgpsh_fullsize": at + "imgpsh_fullsize", at + "imgt1_anim": at + "imgpsh_fullsize_anim", at + "video": at + "video", "data:image/png;base64,AA": "data:image/png;base64,AA",
		pictureProxy + "x%2Fviews%2Fimgo": pictureProxy + "x%2Fviews%2Fimgo"} {
		if got := wholeAt(src); got != want {
			t.Errorf("%s whole is %s", src, got)
		}
	}

	// the whole one isn't there: the light one is better than none
	b2, p2, _ := serveRemote(t)
	p2.files = map[string][]byte{at + "imgo": wide(4)}
	if s := get(b2.pictures("1", `<img src="`+at+`imgo">`)[0].URLPrivate); s != 4 {
		t.Errorf("with no whole one: %d", s)
	}
}

// A photo that somebody changes, or that couldn't be read at first, shows while
// the app is open, and isn't asked for all the time.
func TestPhotoChanges(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	u := User{MRI: "8:orgid:00000000-0000-4000-8000-00000000000a", Name: "Bia Lima"}
	id := b.userID(u.MRI)
	b.sess.World.PutUser(b.user(u))
	b.umu.Lock()
	b.users[id] = u
	b.umu.Unlock()
	status, photo := 503, "um"
	asked := 0
	p.mu.Lock()
	p.hook = func(_, at, _ string, _ bool) (int, string) {
		if !strings.Contains(at, "/photos/240x240/") {
			return 0, ""
		}
		asked++
		return status, `{"base64":"` + base64.StdEncoding.EncodeToString([]byte(photo)) + `","contentType":"image/png"}`
	}
	p.mu.Unlock()
	set := func(s int, what string) { p.mu.Lock(); status, photo = s, what; p.mu.Unlock() }
	look := func(after time.Duration, want int, when string) {
		t.Helper()
		p.mu.Lock()
		was := asked
		p.mu.Unlock()
		b.newFaces(t.Context(), time.Now().Add(after))
		p.mu.Lock()
		defer p.mu.Unlock()
		if asked-was != want {
			t.Errorf("%s: asked %d times, want %d", when, asked-was, want)
		}
	}
	shown := func() string {
		u, _ := call("users.info", "user", id)["user"].(map[string]any)
		profile, _ := u["profile"].(map[string]any)
		at, _ := profile["image_72"].(string)
		return at
	}
	first := shown()
	if first == "" {
		t.Fatal("no picture's address")
	}
	if b.photo(id) != nil {
		t.Fatal("a photo that couldn't be read")
	}
	look(time.Second, 0, "just now")
	set(200, "um")
	look(2*time.Minute, 1, "a while after it couldn't be read")
	eventually(t, "the initials stay where a photo is", func() bool { return shown() != first })
	second := shown()
	if string(b.photo(id)) != "um" {
		t.Error("the photo isn't kept")
	}
	look(2*time.Minute, 0, "read already")
	look(7*time.Hour, 1, "hours later, the same")
	set(200, "dois")
	look(7*time.Hour, 1, "another")
	eventually(t, "the old photo stays", func() bool { return shown() != second && shown() != first })
	third := shown()
	set(503, "")
	look(7*time.Hour, 1, "Teams doesn't answer")
	if string(b.photo(id)) != "dois" {
		t.Error("a photo is lost when Teams doesn't answer")
	}
	set(404, "")
	look(7*time.Hour, 1, "no more photo")
	eventually(t, "the photo that was taken out stays", func() bool { return shown() != third })
	if b.photo(id) != nil {
		t.Error("it is still kept")
	}
	if b.photo("UNOBODY") != nil {
		t.Error("somebody unknown has a photo")
	}
}
