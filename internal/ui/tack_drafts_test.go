package ui

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/fakeslack"
	"github.com/some-du6e/clack/internal/media"
	"github.com/some-du6e/clack/internal/media/mediatest"
)

// What was attached in another run is in the message field again, each file with what it
// is, and goes with the message.
func TestTackDraftFiles(t *testing.T) {
	old := videoBackend
	videoBackend = media.NewFake(media.FakeOptions{Log: func(string, ...any) {}})
	t.Cleanup(func() { videoBackend = old })
	dir := os.Getenv("TACK_CLIP_SHOTS_DIR")
	size, scale := image.Pt(1440, 900), float32(1)
	if dir != "" {
		size, scale = image.Pt(2560, 1600), 2
	}
	e, s, ids := tackWindow(t, "pt-BR", size, scale)
	ch := ids["engenharia-geral"]
	pic := func(c color.RGBA, w, h int) []byte {
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(img, img.Rect, image.NewUniform(c), image.Point{}, draw.Src)
		var b bytes.Buffer
		if err := jpeg.Encode(&b, img, nil); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	with := func(b []byte) func() []byte { return func() []byte { return b } }
	clip, photo, doc := mediatest.GreyGreyRed, pic(color.RGBA{R: 30, G: 120, B: 60, A: 0xff}, 800, 600), []byte("the minutes")
	files := []string{
		s.FS.KeepFile(fakeslack.KeptFile{Name: "Vídeo - 2026-12-31 16.40.02.mp4", Type: "video/mp4", Subtype: "slack_video", Size: int64(len(clip)), Width: 320, Height: 180, At: "a"},
			with(clip), with(pic(color.RGBA{R: 200, G: 90, B: 20, A: 0xff}, 320, 180))),
		s.FS.KeepFile(fakeslack.KeptFile{Name: "quadro.jpg", Type: "image/jpeg", Size: int64(len(photo)), Width: 800, Height: 600, At: "b"}, with(photo), nil),
		s.FS.KeepFile(fakeslack.KeptFile{Name: "Ata.docx", Type: "application/vnd.openxmlformats-officedocument.wordprocessingml.document", Size: int64(len(doc)), At: "c"}, with(doc), nil),
	}
	s.FS.KeepDraft(fakeslack.Draft{FileIDs: files,
		Blocks:       json.RawMessage(`[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"para amanhã"}]}]}]`),
		Destinations: json.RawMessage(`[{"channel_id":"` + ch + `"}]`)})
	e.openChannel(ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	e.until("the draft's files", 10*time.Second, func() bool { e.frame(); return e.channelComposer(ch).Attached() == 3 })
	e.settle(1500 * time.Millisecond)
	if dir != "" {
		e.shotTo(t, dir, "draft-kept")
	}
	got := strings.Join(e.drawnFrame(), "|")
	if !strings.Contains(got, "Ata.docx|DOCX") || strings.Contains(got, "JPEG") { // the picture shows itself
		t.Errorf("the message field has %s", got)
	}
}
