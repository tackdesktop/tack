//go:build darwin && cgo

package huddleui

import (
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/io/system"
	"gioui.org/op/paint"
)

// The huddle's own window on a real desktop, with CLACK_MACOS_WINDOW_TESTS=1 as
// internal/ui's: it opens windows over whatever is there.
var realWindows = os.Getenv("CLACK_MACOS_WINDOW_TESTS") != ""

func TestMain(m *testing.M) {
	if !realWindows {
		os.Exit(m.Run())
	}
	go func() { os.Exit(m.Run()) }()
	app.Main()
}

var keptWindows WindowLayouts // as ui.json has it

func (h *hcHost) HuddleLayouts() WindowLayouts     { return keptWindows }
func (h *hcHost) SetHuddleLayouts(l WindowLayouts) { keptWindows = l }

type windowNow struct {
	large, alone bool
	sizes        sizing
}

// The button goes from one size to the other by the window's right edge, a shared
// screen fills the display and comes back, and the window opens as it was left.
func TestMacHuddleWindow(t *testing.T) {
	if !realWindows {
		t.Skip("CLACK_MACOS_WINDOW_TESTS not set")
	}
	e, _, share := crowd(t, false, 20)
	shots := os.Getenv("CLACK_WINDOW_SHOTS")
	shot := func(name string) {
		if shots != "" {
			_ = exec.Command("screencapture", "-x", filepath.Join(shots, name+".png")).Run()
		}
	}
	open := func() *window {
		e.c.NoWindow = false
		e.c.mu.Lock()
		w := &window{c: e.c, clicks: e.w.clicks, tweak: e.w.tweak}
		w.vids.set = map[string]paint.ImageOp{"share-1": testScreen()}
		e.c.attachWindow(w)
		e.c.mu.Unlock()
		go w.run()
		return w
	}
	now := func(w *window) (n windowNow) {
		got := make(chan windowNow, 1)
		winHost{w}.post(func() { got <- windowNow{w.large, w.expanded, w.sizes} })
		select {
		case n = <-got:
		case <-time.After(20 * time.Second):
			t.Fatal("the window doesn't draw")
		}
		return n
	}
	until := func(w *window, what string, ok func(windowNow) bool) windowNow {
		t.Helper()
		var n windowNow
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if n = now(w); ok(n) {
				time.Sleep(time.Second) // where it ends up
				n = now(w)
				t.Logf("%s: large %v, frame %v, %v dp, full %v, kept %+v", what, n.large, n.sizes.frame, n.sizes.size, n.sizes.full, n.sizes.kept)
				shot(what)
				return n
			}
		}
		t.Fatalf("%s: %+v", what, n)
		return n
	}
	do := func(w *window, f func()) { winHost{w}.post(f) }

	w := open()
	small := until(w, "opens small", func(n windowNow) bool { return !n.large && !n.sizes.frame.Empty() && n.sizes.size.X > 0 })
	do(w, func() { w.setLarge(true) })
	large := until(w, "made large", func(n windowNow) bool { return n.large })
	if wa := large.sizes.disp.WorkArea; large.sizes.frame.Dx() < min(largeWinW, wa.Dx())-1 || !large.sizes.frame.In(wa.Inset(-1)) {
		t.Errorf("large at %v, on %v", large.sizes.frame, wa)
	}
	do(w, func() { w.setLarge(false) })
	again := until(w, "made small", func(n windowNow) bool { return !n.large })
	if again.sizes.frame.Size() != small.sizes.frame.Size() || again.sizes.frame.Max.X != large.sizes.frame.Max.X {
		t.Errorf("small again at %v, was %v, from %v", again.sizes.frame, small.sizes.frame, large.sizes.frame)
	}
	do(w, func() { w.setLarge(true) })
	until(w, "large again", func(n windowNow) bool { return n.large })
	share(1)
	do(w, func() { w.tweak = e.w.tweak })
	until(w, "a screen", func(n windowNow) bool { return n.large })
	gone := func(w *window) {
		go w.w.Perform(system.ActionClose)
		for end := time.Now().Add(20 * time.Second); e.c.WindowOpen(); time.Sleep(50 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("it doesn't close")
			}
		}
	}
	gone(w)
	if !keptWindows.Large || keptWindows.Expanded.rect() != large.sizes.frame {
		t.Errorf("kept %+v", keptWindows)
	}
	keptWindows.Expanded = WindowFrame{X: 40, Y: 60, Width: 900, Height: 600, Placed: true}
	w = open()
	n := until(w, "opens as it was left", func(n windowNow) bool { return n.large && !n.sizes.frame.Empty() })
	if got := n.sizes.frame; got != image.Rect(40, 60, 940, 660) {
		t.Errorf("opened at %v", got)
	}

	// the whole display and back, last: the runner goes into full screen and never
	// out of it, whoever asks (docs/NATIVE.md)
	was := n.sizes.frame
	do(w, func() { w.fullScreen(true) })
	until(w, "the whole display", func(n windowNow) bool { return n.sizes.full && n.alone })
	do(w, func() { w.fullScreen(false) })
	for _, what := range []string{"back from it", "back at once"} {
		for end := time.Now().Add(20 * time.Second); now(w).sizes.full; time.Sleep(200 * time.Millisecond) {
			if time.Now().After(end) {
				t.Skipf("%s: this desktop doesn't leave full screen", what)
			}
		}
		back := until(w, what, func(n windowNow) bool { return !n.sizes.full && !n.alone })
		if back.sizes.frame != was || back.sizes.kept.Expanded.rect() != was {
			t.Errorf("%s: at %v, with %v kept as the large window's place; it was at %v", what, back.sizes.frame, back.sizes.kept.Expanded, was)
		}
		if what == "back at once" {
			break
		}
		do(w, func() { w.fullScreen(true) })
		time.Sleep(300 * time.Millisecond) // before the display has it
		do(w, func() { w.fullScreen(false) })
		time.Sleep(3 * time.Second)
	}
	gone(w)
}
