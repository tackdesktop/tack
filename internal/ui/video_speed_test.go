package ui

import (
	"fmt"
	"image"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"github.com/some-du6e/clack/internal/ui/popups"
)

// A video's speed in the window: picked over the inline player, kept, in force in the
// viewer, and changed there with its keys and its menu.
func TestVideoSpeedControl(t *testing.T) {
	viewerVideos(t)
	e := filesEnv(t, image.Pt(1440, 900), false)
	m := e.filesMsg("video")
	tile := vvTile(t, e, m.TS)
	e.clickAt(vvMid(tile), time.Second)
	e.until("the video plays", 10*time.Second, func() bool { p, _, ok := inlineState(e, m.TS); return ok && p })
	e.videoHover(vvMid(tile), 1500*time.Millisecond)
	e.frame()
	shot := func(name string) {
		if dir := os.Getenv("TACK_SHOT"); dir != "" {
			e.shotTo(t, dir, name)
		}
	}
	shot("speed-bar")
	st, _ := e.videoState(m.TS)
	if st.Speed.Empty() {
		t.Fatalf("no speed over a tile of %v", tile)
	}
	at := vvMid(st.Speed).Add(tile.Min)
	e.clickAt(at, 2*time.Second)
	menu := func() *popups.Menu {
		if len(e.a.overlays) == 0 {
			return nil
		}
		mn, _ := e.a.overlays[len(e.a.overlays)-1].(*popups.Menu)
		return mn
	}
	e.until("the speeds", 5*time.Second, func() bool { return menu() != nil })
	e.settle(300 * time.Millisecond)
	shot("speed-menu")
	if got := menu().Labels(); !slices.Contains(got, "1x") || !slices.Contains(got, "2x") {
		t.Fatalf("the menu has %q", got)
	}
	for _, it := range menu().Items() {
		if it.Label == "1.5x" {
			menu().Dismiss()
			it.Do()
		}
	}
	e.until("the video at 1.5x", 5*time.Second, func() bool { st, _ := e.videoState(m.TS); return st.Rate == 1.5 })
	e.settle(300 * time.Millisecond)
	e.videoHover(vvMid(tile), 3*time.Second)
	e.frame()
	shot("speed-set")
	e.until("it is kept", 5*time.Second, func() bool { v, _ := e.fs.Pref("media_playback_speed"); return fmt.Sprint(v) == "1.5" })

	ex, ok := inlineExpand(e, m.TS)
	if !ok {
		t.Fatal("no Expand")
	}
	e.clickAt(vvMid(ex), 4*time.Second)
	e.until("the viewer plays it", 10*time.Second, func() bool { st, ok := viewerState(e); return ok && st.playing })
	speed := func() string {
		s := e.a.vids.Speeds()
		return s.Labels[s.Selected]
	}
	for _, k := range []struct {
		name key.Name
		mods key.Modifiers
		want string
	}{{"L", 0, "1.75x"}, {">", key.ModShift, "2x"}, {"L", 0, "2x"}, {"J", 0, "1.75x"}, {"<", key.ModShift, "1.5x"}} {
		e.press(k.name, k.mods)
		if got := speed(); got != k.want {
			t.Errorf("%s in the viewer: %s, want %s", k.name, got, k.want)
		}
	}
	lb, _ := e.a.overlays[len(e.a.overlays)-1].(*popups.Lightbox)
	if lb == nil {
		t.Fatal("no viewer")
	}
	e.clickAt(vvMid(lb.MoreRect()), 6*time.Second)
	e.until("its menu", 5*time.Second, func() bool { return menu() != nil })
	e.settle(200 * time.Millisecond)
	shot("speed-viewer")
	if got := menu().Labels(); len(got) == 0 || !strings.HasPrefix(got[0], "Playback speed") {
		t.Errorf("the viewer's menu has %q", got)
	} else if it := menu().Items()[0]; it.Right != "1.5x" || len(it.Sub) != 8 || !it.Sub[5].Checked {
		t.Errorf("its speed says %q with %d beside it", it.Right, len(it.Sub))
	}
}
