package ui

import (
	"image"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/ui/aloud"
	"github.com/some-du6e/clack/internal/ui/popups"
)

// A screen reader finds every control of the large player and of the mini one.
func TestTackReadPlayers(t *testing.T) {
	viewerVideos(t)
	e := filesEnv(t, image.Pt(1440, 900), false)
	aloud.Set(true)
	defer aloud.Set(false)
	aloud.Nameless = true
	defer func() { aloud.Nameless = false }()
	has := func(where string, in image.Rectangle, names ...string) {
		t.Helper()
		e.settle(300 * time.Millisecond)
		e.drawnFrame()
		var all []string
		for _, it := range aloud.Read(&e.r, e.size) {
			if it.Kind == aloud.Text || !it.At.In(in) || max(it.At.Dx(), it.At.Dy()) <= 12 { // a corner to size it by
				continue
			}
			name := it.Name
			if it.Kind == aloud.Slide {
				name += " ="
			}
			if name == "" {
				t.Errorf("%s: what is at %v has no name", where, it.At)
			}
			all = append(all, name)
		}
		got := strings.Join(all, "; ") + "; "
		for _, n := range names {
			if !strings.Contains(got, n+"; ") {
				t.Errorf("%s has no %q: %s", where, n, got)
			}
		}
	}
	m := e.filesMsg("video")
	tile := vvTile(t, e, m.TS)
	e.clickAt(vvMid(tile), time.Second)
	e.until("the video plays", 10*time.Second, func() bool { p, _, ok := inlineState(e, m.TS); return ok && p })
	e.videoHover(vvMid(tile), 1500*time.Millisecond)
	e.frame()
	ex, _ := inlineExpand(e, m.TS)
	e.clickAt(vvMid(ex), 4*time.Second)
	e.until("the viewer plays it", 10*time.Second, func() bool { st, ok := viewerState(e); return ok && st.playing })
	has("the viewer", image.Rectangle{Max: e.size}, "Time scrubber =", "Pause", "Mute", "Dock to corner", "More actions", "Close")
	e.press("⎋", 0)
	clk := 6 * time.Second
	pipDock(t, e, &clk)
	has("the mini player", e.a.pip.rect, "Time scrubber =", "Pause", "Mute", "Playback speed, 1x", "Expand", "Jump to message", "Close")

	six := e.filesMsg("six images")
	e.a.ShowOverlay(popups.NewLightbox(e.a, *docFiles(six)[1].Thumb, six))
	has("a photo", image.Rectangle{Max: e.size}, "Rotate", "Zoom out", "Zoom =", "Zoom in", "Download", "Close", "Previous media item", "Next media item")
}
