package messages

import (
	"time"

	"github.com/some-du6e/clack/internal/core"
)

// Several windows can show lists of one session: the main one, the huddle's with its
// conversation, and the conversations in windows of their own. A list is on screen when
// its own window's latest frame drew it, and what changes in one wakes them all.

// BesideHost is a Host of a window that isn't the main one.
type BesideHost interface {
	// WindowID is the window's number, from HuddleWindow to Windows-1.
	WindowID() int
}

const (
	HuddleWindow = 1 // the huddle's own window
	Windows      = 8 // as many as can show lists, the main one (0) included
)

type frameClock struct{ frame, prev time.Time }

func windowOf(h Host) int {
	if b, ok := h.(BesideHost); ok {
		return b.WindowID()
	}
	return 0
}

// shows notes the window h shows lists in. hubsMu held.
func (hb *hub) shows(h Host) {
	if w := windowOf(h); w != 0 {
		hb.beside[w] = h
	} else {
		hb.h = h
	}
}

// drewNow reports whether m is in the latest frame of one of the windows. hb.mu
// held.
func (hb *hub) drewNow(m *model) bool {
	for w := range hb.clocks {
		if (w == 0 || !hb.clocks[w].frame.IsZero()) && m.drawnIn[w].Equal(hb.clocks[w].frame) {
			return true
		}
	}
	return false
}

// CloseBeside says window w, not the main one, shows no list any more.
// Under the frame lock.
func CloseBeside(app *core.App, w int) {
	hubsMu.Lock()
	hb := hubs[app]
	if hb != nil {
		hb.beside[w] = nil
	}
	hubsMu.Unlock()
	if hb == nil {
		return
	}
	hb.mu.Lock()
	hb.clocks[w] = frameClock{}
	hb.mu.Unlock()
	for _, p := range paneLast {
		if s := *p; s != nil && s.hb == hb && s.window == w {
			s.closeEdits()
			*p = nil
		}
	}
}
