package teams

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	gifs "image/gif"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/slack"
)

func drawn(w, h int, as func(*bytes.Buffer, image.Image) error) []byte {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range m.Pix {
		m.Pix[i] = 0xff
	}
	for x := range w {
		m.Set(x, h/2, color.RGBA{0xc0, 0x20, 0x20, 0xff})
	}
	var b bytes.Buffer
	if err := as(&b, m); err != nil {
		panic(err)
	}
	return b.Bytes()
}

func asPNG(b *bytes.Buffer, m image.Image) error { return png.Encode(b, m) }
func asJPEG(b *bytes.Buffer, m image.Image) error {
	return jpeg.Encode(b, m, nil)
}
func asGIF(b *bytes.Buffer, m image.Image) error { return gifs.Encode(b, m, nil) }

// An emoji that is added: its picture goes to the whole organisation, its name to Teams,
// and it is there to be used at once.
func TestNewEmoji(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	b.remote.media, b.remote.me.Tenant = "https://br-prod.asyncgw.teams.microsoft.com", "11111111-2222-3333-4444-555555555555"
	c := slack.New(b.Session().Creds())
	add := func(name string, picture []byte) (string, map[string]string) {
		var r struct {
			Emoji map[string]string `json:"emoji"`
		}
		err := c.CallMultipart(slack.NoBackoff(context.Background()), "emoji.add", map[string][]string{"mode": {"data"}, "name": {name}}, "image", name+".png", picture, &r)
		var no *slack.Error
		if errors.As(err, &no) {
			return no.Code, nil
		}
		if err != nil {
			t.Fatal(err)
		}
		return "", r.Emoji
	}
	wide := drawn(300, 100, asJPEG)
	p.set("POST /customemoji/metadata", `{"id":"navio-pronto;0-novo-d1-aa","shortcuts":["navio-pronto"]}`)
	code, made := add("navio-pronto", wide)
	if code != "" || made["name"] != "navio-pronto" || !strings.Contains(made["url"], "img/teams/media/") {
		t.Fatalf("added: %q %v", code, made)
	}
	if len(p.stored) != 1 || p.stored[0].reader != "*:tid:11111111-2222-3333-4444-555555555555" || p.stored[0].mode != "Unknown" {
		t.Fatalf("the picture went as %+v", p.stored)
	}
	got, kind, err := image.Decode(bytes.NewReader(p.stored[0].data))
	if err != nil || kind != "png" || got.Bounds().Size() != image.Pt(128, 128) {
		t.Fatalf("the picture is a %s of %v: %v", kind, got.Bounds(), err)
	}
	if _, _, _, a := got.At(64, 10).RGBA(); a != 0 {
		t.Error("the room above it isn't empty")
	}
	if _, _, _, a := got.At(64, 64).RGBA(); a == 0 {
		t.Error("it isn't in the middle")
	}
	var body struct {
		Shortcuts []string
		Document  string `json:"documentId"`
	}
	if err := json.Unmarshal([]byte(p.lastOf("POST", "/customemoji/metadata")), &body); err != nil || len(body.Shortcuts) != 1 || body.Shortcuts[0] != "navio-pronto" || body.Document != storedAs {
		t.Errorf("Teams was told %+v: %v", body, err)
	}
	if em, _ := call("emoji.list")["emoji"].(map[string]any); em["navio-pronto"] != made["url"] {
		t.Errorf("the list: %v", em)
	}
	if html := b.emojiHTML("navio-pronto"); !strings.Contains(html, `itemid="navio-pronto;0-novo-d1-aa"`) {
		t.Errorf("in a message: %s", html)
	}

	asked := p.count("customemoji")
	if code, _ := add("navio-pronto", wide); code != "error_name_taken" || p.count("customemoji") != asked || len(p.stored) != 1 {
		t.Errorf("one there is: %q", code)
	}
	if code, _ := add("heart", wide); code != "error_name_taken_i18n" || len(p.stored) != 1 {
		t.Errorf("a standard one's name: %q", code)
	}
	if code, _ := add("texto", []byte("isto não é imagem")); code != "error_bad_format" || len(p.stored) != 1 {
		t.Errorf("no picture: %q", code)
	}
	status, answer := 409, "null"
	p.hook = func(method, u, _ string, _ bool) (int, string) {
		if method == "POST" && strings.Contains(u, "/customemoji/metadata") {
			return status, answer
		}
		return 0, ""
	}
	for _, c := range []struct {
		status       int
		answer, want string
	}{
		{409, "null", "error_name_taken"}, // somebody else's, since the list was read
		{403, "null", "restricted_action"},
		{400, `{"title":"Max number of emojis 5000 has been exceeded"}`, "emoji_limit_reached"},
		{400, `"Max number of emojis 5000 has been exceeded"`, "emoji_limit_reached"},
		{500, "null", "service_error"},
	} {
		status, answer = c.status, c.answer
		if code, _ := add("outro", wide); code != c.want {
			t.Errorf("%d %s: %q, not %q", c.status, c.answer, code, c.want)
		}
	}
	p.storing = 403 // the service of pictures says no: nothing is named
	asked = p.count("customemoji")
	if code, _ := add("mais-um", wide); code != "restricted_action" || p.count("customemoji") != asked {
		t.Errorf("no picture there: %q", code)
	}
	if em, _ := call("emoji.list")["emoji"].(map[string]any); em["outro"] != nil || em["mais-um"] != nil {
		t.Errorf("a refused one is in the list: %v", em)
	}
}

// Nothing is added where nothing may be written.
func TestNewEmojiReadOnly(t *testing.T) {
	b, p, _ := serveRemoteAs(t, false)
	b.remote.media, b.remote.me.Tenant = "https://br-prod.asyncgw.teams.microsoft.com", "t"
	if _, _, err := b.NewEmoji("navio", drawn(8, 8, asPNG)); err == nil || len(p.stored) != 0 || p.count("customemoji") != 0 {
		t.Errorf("added: %v %v", err, p.asked)
	}
	b.remote.write, b.remote.only = true, chatID
	if _, _, err := b.NewEmoji("navio", drawn(8, 8, asPNG)); err == nil || len(p.stored) != 0 || p.count("customemoji") != 0 {
		t.Errorf("added where only one conversation may be written in: %v %v", err, p.asked)
	}
}

func TestEmojiPicture(t *testing.T) {
	small, moving := drawn(64, 64, asPNG), drawn(300, 100, asGIF)
	for what, c := range map[string]struct {
		in   []byte
		same bool
		side int
	}{
		"a small square":   {small, true, 64},
		"one that moves":   {moving, true, 0},
		"a small wide one": {drawn(40, 20, asPNG), false, 40},
		"a tall photo":     {drawn(200, 900, asJPEG), false, 128},
		"a big square":     {drawn(512, 512, asPNG), false, 128},
		"a hair":           {drawn(600, 1, asPNG), false, 128},
	} {
		out, err := emojiPicture(c.in)
		if err != nil {
			t.Errorf("%s: %v", what, err)
			continue
		}
		if bytes.Equal(out, c.in) != c.same {
			t.Errorf("%s: as it was is %v", what, !c.same)
		}
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(out)); err != nil || c.side != 0 && (cfg.Width != c.side || cfg.Height != c.side) {
			t.Errorf("%s: %dx%d %v", what, cfg.Width, cfg.Height, err)
		}
	}
	var no *demo.Refusal
	if _, err := emojiPicture(append(moving, make([]byte, emojiBytes)...)); !errors.As(err, &no) || no.Code != "error_too_big" {
		t.Errorf("a huge one that moves: %v", err)
	}
}
