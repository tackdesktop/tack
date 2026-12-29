package messages

import (
	"time"

	"github.com/some-du6e/clack/internal/core"
)

// Two windows can show lists of one session: the main one and, beside it, the
// huddle's with its conversation. A list is on screen when its own window's
// latest frame drew it, and what changes in one wakes both.

// BesideHost is a Host of the window beside the main one.
type BesideHost interface{ BesideMain() }

type frameClock struct{ frame, prev time.Time }

func windowOf(h Host) int {
	if _, ok := h.(BesideHost); ok {
		return 1
	}
	return 0
}

// shows notes the window h shows lists in. hubsMu held.
func (hb *hub) shows(h Host) {
	if windowOf(h) == 1 {
		hb.beside = h
	} else {
		hb.h = h
	}
}

// drewNow reports whether m is in the latest frame of either window. hb.mu
// held.
func (hb *hub) drewNow(m *model) bool {
	return m.drawnIn[0].Equal(hb.clocks[0].frame) || !hb.clocks[1].frame.IsZero() && m.drawnIn[1].Equal(hb.clocks[1].frame)
}

// CloseBeside says the window beside the main one shows no list any more.
// Under the frame lock.
func CloseBeside(app *core.App) {
	hubsMu.Lock()
	hb := hubs[app]
	if hb != nil {
		hb.beside = nil
	}
	hubsMu.Unlock()
	if hb == nil {
		return
	}
	hb.mu.Lock()
	hb.clocks[1] = frameClock{}
	hb.mu.Unlock()
	for _, p := range paneLast {
		if s := *p; s != nil && s.hb == hb && s.window == 1 {
			s.closeEdits()
			*p = nil
		}
	}
}
