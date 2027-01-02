package huddleui

import (
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/widget"

	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/ui/aloud"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// reader draws a surface for a screen reader, with the pointer at over where that is in
// it, and gives what it stops at.
func reader(t *testing.T, w, h int, over image.Point, draw func(gtx C)) []aloud.Item {
	t.Helper()
	aloud.Set(true)
	aloud.Nameless = true
	defer func() { aloud.Set(false); aloud.Nameless = false }()
	var (
		r  input.Router
		sz = image.Pt(w, h)
	)
	for i := range 4 {
		var ops op.Ops
		gtx := shotCtx(&ops, w, h)
		gtx.Source, gtx.Now = r.Source(), time.Now()
		gtx.Metric.PxPerDp, gtx.Metric.PxPerSp = 1, 1
		gtx.Constraints.Min, gtx.Constraints.Max = sz, sz
		draw(gtx)
		r.Frame(&ops)
		if i == 0 && over.In(image.Rectangle{Max: sz}) {
			r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(float32(over.X), float32(over.Y))})
		}
	}
	return aloud.Read(&r, sz)
}

// The windows of a huddle for a screen reader: every button says what it does, whatever
// is drawn on it.
func TestReadHuddle(t *testing.T) {
	away := image.Pt(-1, -1)
	check := func(name string, items []aloud.Item, want ...string) {
		t.Helper()
		var all []string
		for _, it := range items {
			if it.Kind != aloud.Text && strings.TrimSpace(it.Name) == "" {
				t.Errorf("%s: a button with no name at %v", name, it.At)
			}
			says := it.Name
			if it.Kind == aloud.Slide {
				says += " = " + it.Value
			}
			if it.Off {
				says += " (off)"
			}
			if it.Selected || it.On {
				says += " (on)"
			}
			all = append(all, says)
		}
		t.Logf("%s: %q", name, all)
		for _, w := range want {
			ok := false
			for _, s := range all {
				ok = ok || s == w
			}
			if !ok {
				t.Errorf("%s: no %q in %q", name, w, all)
			}
		}
	}
	for _, sf := range hudSurfaces(t) {
		if sf.draw == nil {
			continue
		}
		want := map[string][]string{
			"window":           {"Show large window", "Remote Example", "Mute mic", "Audio settings", "Raise hand", "Add reaction", "Leave"},
			"dock":             {"Mute mic", "Raise hand", "Leave"},
			"invite-window-dm": {"Decline", "Be there soon", "Join"},
			"share-picker":     {"Screen 1"},
			"share-mini-panel": {"Mute microphone", "Turn on camera", "Stop Sharing"},
		}[sf.name]
		check(sf.name, reader(t, sf.w, sf.h, away, sf.draw), want...)
	}

	e, _, share := crowd(t, false, 20)
	whole := func(gtx C) { e.w.layout(gtx) }
	look := func(name string, w, h int, over image.Point, want ...string) {
		t.Helper()
		check(name, reader(t, w, h, over, whole), want...)
	}
	e.w.vids.set = map[string]paint.ImageOp{"share-1": testScreen(), "share-2": testScreen()}
	settle(t, e, 1280, 800)
	look("many", 1280, 800, away, "Show mini window", "Go to next page", "Page 1 of 2 (on)", "Page 2 of 2")
	look("over somebody", 1280, 800, image.Pt(640, 200), "More actions")
	share(1)
	look("a screen", 1280, 800, away, "Screen of Remote Example", "Back to grid", "Go full screen", "Zoom in", "Zoom out (off)", "Zoom = 0%")
	e.w.zoom.set(2, f32.Point{})
	look("zoomed", 1280, 800, away, "Zoom in", "Zoom out", "Reset zoom", "Zoom = 50%")
	share(1, 2)
	e.w.click("share-grid").Click()
	look("two screens in the grid", 1280, 800, away, "View Remote Example’s screen")
	e.w.click("share-tile:share-1").Click()
	look("compact, a screen", 589, 351, away, "Previous screen (off)", "Next screen")

	th := theme.New(false)
	var cl previewClicks
	var vid videoOps
	v := previewView{Self: huddle.FakeSelfUser, MicOn: true, Labels: [3]string{"Microphone", "Speakers", "Camera"}}
	check("before joining", reader(t, previewW, previewH, away, func(gtx C) { layoutPreview(gtx, th, e.c, v, &cl, &vid) }), "Mute mic", "Turn on camera", "Microphone")

	share(1)
	alone := &window{c: e.c, th: e.w.th, clicks: map[string]*widget.Clickable{}, popout: "share-1", popoutUser: huddle.FakeRemoteUser, tweak: e.w.tweak}
	alone.vids.set = e.w.vids.set
	check("a screen in its own window", reader(t, 960, 600, away, func(gtx C) { alone.layout(gtx) }),
		"Screen of Remote Example", "Go full screen", "Pop back into huddle window", "Close screen share window", "Zoom = 0%")
}
