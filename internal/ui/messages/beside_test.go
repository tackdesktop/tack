package messages

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/ui/theme"
)

type besideHost struct{ askingHost }

func (besideHost) WindowID() int { return HuddleWindow }

// The huddle's window shows a conversation beside the main window's, and draws
// all the time. A message in either is drawn in its own, live, and still is in
// the main one once the huddle's is gone.
func TestTwoWindows(t *testing.T) {
	app, _ := newTestApp(t)
	var asked, askedBeside atomic.Int64
	th := theme.New(false)
	main := NewChannelView(askingHost{coreHost{app: app, th: th}, &asked}, tGen)
	drawMain := frameFn(main)
	until(t, 5*time.Second, "the main window's list open", drawMain, func() bool { return main.s.mounted() })
	beside := NewChannelViewIn(besideHost{askingHost{coreHost{app: app, th: th}, &askedBeside}}, tBotDM, "huddle")
	drawBeside := frameFn(beside)
	until(t, 5*time.Second, "the huddle's list open", drawBeside, func() bool { return beside.s.mounted() })
	hb := hubFor(askingHost{coreHost{app: app, th: th}, &asked})
	both := func(when string) {
		t.Helper()
		for range 5 { // the main window has nothing new to draw meanwhile
			time.Sleep(2 * time.Millisecond)
			drawBeside()
		}
		for _, ch := range []string{tGen, tBotDM} {
			if !hb.redraws(core.Event{Type: "message", Channel: ch}) {
				t.Errorf("%s: a message in %s isn't drawn", when, ch)
			}
		}
		if !main.s.mounted() || !beside.s.mounted() {
			t.Errorf("%s: mounted: %v and %v", when, main.s.mounted(), beside.s.mounted())
		}
		a, b := asked.Load(), askedBeside.Load()
		if hb.invalidate(); asked.Load() == a || askedBeside.Load() == b {
			t.Errorf("%s: one of the windows isn't woken", when)
		}
	}
	both("side by side")

	CloseBeside(app, HuddleWindow)
	b := askedBeside.Load()
	if hb.invalidate(); askedBeside.Load() != b {
		t.Error("the closed window is woken")
	}
	if a := asked.Load(); a == 0 {
		t.Error("the main one isn't")
	}
	if hb.redraws(core.Event{Type: "message", Channel: tBotDM}) {
		t.Error("the closed window's conversation still redraws")
	}
	if !hb.redraws(core.Event{Type: "message", Channel: tGen}) {
		t.Error("the main window's doesn't any more")
	}
}
