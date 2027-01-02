package videoplayer

import (
	"image"
	"strings"
	"testing"
	"time"

	gkey "gioui.org/io/key"
	"gioui.org/io/pointer"

	"github.com/some-du6e/clack/internal/media/mediatest"
	"github.com/some-du6e/clack/internal/ui/aloud"
)

// told is what a screen reader finds of the tile, each as "name" or "name = value".
func (g *tileRig) told() (out []string, items []aloud.Item) {
	g.frame()
	items = aloud.Read(&g.router, g.size)
	for _, it := range items {
		s := it.Name
		if it.Kind == aloud.Slide {
			s += " = " + it.Value
		}
		if it.Focused {
			s += " *"
		}
		out = append(out, s)
	}
	return out, items
}

// clickOn is the reader's press of an item, or its click at x along a slider.
func (g *tileRig) clickOn(p image.Point) {
	g.ev(pointer.Move, p, 0)
	g.ev(pointer.Press, p, pointer.ButtonPrimary)
	g.ev(pointer.Release, p, 0)
}

// A screen reader finds the controls of a video, which are drawn only under the
// pointer, and a press of each does what it says.
func TestReadVideo(t *testing.T) {
	aloud.Set(true)
	defer aloud.Set(false)
	c, _ := fakeEnv(t)
	c.env.SpeedMenu = func(_ image.Rectangle, _ SpeedMenu, closed func()) { closed() }
	g := &tileRig{c: c, r: c.Row("channel", "C1", "1.0", &cornerHost{}), f: videoFile("F1"), size: image.Pt(480, 270), at: time.Second}
	g.f.DurationMS = 83000
	g.frame()
	all := func(want string) []aloud.Item {
		t.Helper()
		got, items := g.told()
		if s := strings.Join(got, "; "); s != want {
			t.Fatalf("read %q, want %q", s, want)
		}
		return items
	}
	items := all("Play, 1 minute, 23 seconds; Time scrubber = 0 seconds; Mute; Playback speed, 1x; Expand; Dock to corner; More actions")
	g.clickOn(mid(items[2].At))
	all("Play, 1 minute, 23 seconds; Time scrubber = 0 seconds; Unmute; Playback speed, 1x; Expand; Dock to corner; More actions")
	g.clickOn(mid(items[0].At))
	waitForTile(t, c, g.r, g.f, "playing", 5*time.Second, func() bool { g.frame(); return state(t, c, g.r, g.f).Playing })
	if got, _ := g.told(); got[0] != "Pause" {
		t.Errorf("playing, it offers %q", got[0])
	}
	g.focusOn(fMute)
	got, _ := g.told()
	if s := strings.Join(got, "; "); !strings.Contains(s, "Unmute *; Volume = 0%; ") {
		t.Errorf("with the keys on Mute: %q", s)
	}
}

func mid(r image.Rectangle) image.Point { return r.Min.Add(r.Max).Div(2) }

// The same for a voice message, which the keys reach too: its buttons with Space and
// Enter, its scrubber with the arrows.
func TestReadAudioAndItsKeys(t *testing.T) {
	a := audioEnv(t, nil, map[string][]byte{clipAAC: mediatest.TonesAAC, clipURL: mediatest.TonesWebM})
	c := a.c
	menus := 0
	c.env.SpeedMenu = func(image.Rectangle, SpeedMenu, func()) { menus++ }
	g := &tileRig{c: c, r: c.Row("channel", "C1", "1.0", nil), f: clipFile(), size: image.Pt(426, 60), at: time.Second}
	g.frame()
	if got, _ := g.told(); len(got) > 0 {
		t.Fatalf("nobody reads, and there is %q", got)
	}
	aloud.Set(true)
	defer aloud.Set(false)
	g.frame()
	got, items := g.told()
	if s := strings.Join(got, "; "); s != "Play, 12 seconds; Time scrubber = 0 seconds; Playback speed, 1x; More actions" {
		t.Fatalf("read %q", s)
	}
	track := items[1].At
	g.clickOn(mid(items[2].At))
	if menus != 1 {
		t.Errorf("a press of the speed opened %d menus", menus)
	}

	g.focusOn(fSpeed)
	g.press(gkey.NameSpace, 0)
	if menus != 2 {
		t.Errorf("Space on the speed: %d menus", menus)
	}
	g.focusOn(fPill)
	g.press(gkey.NameReturn, 0)
	waitFor(t, "playing", 10*time.Second, func() bool { st := state(t, c, g.r, g.f); return st.Playing && !st.Loading })
	if got, _ := g.told(); got[0] != "Pause *" {
		t.Errorf("playing, with the keys on it: %q", got[0])
	}
	g.press(gkey.NameSpace, 0)
	waitFor(t, "paused", 5*time.Second, func() bool { return !state(t, c, g.r, g.f).Playing })

	g.focusOn(fScrub)
	for _, k := range []struct {
		name gkey.Name
		want time.Duration
	}{{gkey.NameHome, 0}, {gkey.NamePageUp, 300 * time.Millisecond}} {
		g.press(k.name, 0)
		if at := state(t, c, g.r, g.f).Elapsed; at < k.want || at > k.want+700*time.Millisecond {
			t.Errorf("%s went to %v, want %v", k.name, at, k.want)
		}
	}
	waitFor(t, "plays from there", 5*time.Second, func() bool { return state(t, c, g.r, g.f).Playing })
	g.clickOn(image.Pt(track.Min.X+track.Dx()*6/10, mid(track).Y))
	if at := state(t, c, g.r, g.f).Elapsed; at < 1700*time.Millisecond || at > 2500*time.Millisecond {
		t.Errorf("six tenths along went to %v of 3 s", at)
	}

	// one that is still going up has nothing to press
	g.f.Pending = true
	g.frame()
	if got, items := g.told(); len(items) != 1 || !items[0].Off {
		t.Errorf("going up: %q", got)
	}
}
