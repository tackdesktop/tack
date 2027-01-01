package ui

import (
	"bytes"
	"context"
	"image"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"github.com/some-du6e/clack/internal/media"
	"github.com/some-du6e/clack/internal/media/mediatest"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/composer"
)

// Sound kept in the company's storage plays in the conversation, read by the
// service, and a clip can be recorded for one. With TACK_CLIP_SHOTS_DIR it is
// drawn.
func TestTackAudio(t *testing.T) {
	old := videoBackend
	videoBackend = media.NewFake(media.FakeOptions{Log: func(string, ...any) {}})
	t.Cleanup(func() { videoBackend = old })
	size, scale := image.Pt(1440, 900), float32(1)
	dir := os.Getenv("TACK_CLIP_SHOTS_DIR")
	if dir != "" {
		size, scale = image.Pt(2560, 1600), 2
	}
	e, s, _ := tackWindow(t, "pt-BR", size, scale)
	asked := ""
	c := e.a.Core()
	c.Stored = func(_ context.Context, link string, off int64) (io.ReadCloser, slack.RangeInfo, error) {
		asked = link
		return io.NopCloser(bytes.NewReader(mediatest.TonesWAV[off:])), slack.RangeInfo{Status: 206, Total: int64(len(mediatest.TonesWAV)), Seekable: true}, nil
	}
	dm := ""
	for _, id := range c.S.ConvIDs() {
		cv, _ := c.Conv(id)
		if u, ok := c.User(cv.User); ok && cv.Kind == "im" && strings.HasPrefix(u.RealName, "Elisa") {
			dm = id
		}
	}
	e.openChannel(dm)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(dm) > 0 })
	e.settle(500 * time.Millisecond)

	if !composer.RecordsAudio(c, dm) && !c.AudioClipsAllowed(dm) {
		t.Error("no clips are recorded here")
	}
	plays := 0
	for _, m := range s.World.History(dm) {
		for i := range m.Files {
			if f := &m.Files[i]; f.AAC != "" {
				plays++
				rc, info, err := openVideo(context.Background(), c, f.AAC, 0)
				if err != nil {
					t.Fatal(err)
				}
				got, _ := io.ReadAll(rc)
				if asked != f.URLPrivate || len(got) != len(mediatest.TonesWAV) || info.Total != int64(len(got)) {
					t.Errorf("%s: asked for %s, %d bytes of %d", f.Name, asked, len(got), info.Total)
				}
			}
		}
	}
	if plays != 3 { // two documents and a voice message
		t.Errorf("%d play, not 3", plays)
	}
	if dir != "" {
		e.shotTo(t, dir, "audio")
	}
}

// Before everybody in a channel is called, the app asks, and says how many
// they are: @aqui too, which Teams gives to all of them.
func TestTackWarnsBeforeCallingAll(t *testing.T) {
	size, scale := image.Pt(1440, 900), float32(1)
	dir := os.Getenv("TACK_CLIP_SHOTS_DIR")
	if dir != "" {
		size, scale = image.Pt(2560, 1600), 2
	}
	e, s, ids := tackWindow(t, "pt-BR", size, scale)
	ch := ids["engenharia-geral"]
	e.openChannel(ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	before := len(s.World.History(ch))
	e.r.Queue(key.EditEvent{Text: "oi @aqui"})
	e.settle(600 * time.Millisecond)
	if dir != "" {
		e.shotTo(t, dir, "here")
	}
	e.press(key.NameReturn, 0) // picks @here
	e.settle(300 * time.Millisecond)
	e.press(key.NameReturn, 0) // sends
	e.until("the question", 5*time.Second, func() bool { return len(e.a.overlays) > 0 && e.a.overlayOpen() })
	e.settle(1500 * time.Millisecond)
	if dir != "" {
		e.shotTo(t, dir, "warning")
	}
	if n := len(s.World.History(ch)); n != before {
		t.Errorf("sent without asking: %d messages, there were %d", n, before)
	}
	e.press(key.NameTab, 0)
	e.press(key.NameReturn, 0) // Send
	e.until("the message", 5*time.Second, func() bool { return len(s.World.History(ch)) > before })
	if !slices.ContainsFunc(s.World.History(ch), func(m slack.Message) bool { return strings.Contains(string(m.Blocks), `"range":"channel"`) }) { // Teams has no @here
		t.Error("it doesn't call anybody")
	}
	e.settle(1200 * time.Millisecond)
	if dir != "" {
		e.shotTo(t, dir, "sent")
	}
}
