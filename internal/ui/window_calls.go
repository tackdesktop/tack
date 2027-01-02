package ui

import (
	"sync"

	"gioui.org/app"
)

// windowCalls is what a window was asked for and didn't do yet, in the order it was asked.
//
// Each waits for the window's thread. On a Mac that is the one thread of all the windows,
// and it waits too: for the frame it asked a window for, and for a window to take an event,
// which takes the frame lock. So nothing may wait for it in a frame, where the lock is
// held, nor in what was posted: bringing the main window forward from a conversation's own
// window, or naming it after what came to the front, hung the app for good. On Linux a
// window has no thread but its loop's goroutine, and no other may touch it. So the loop
// does them, once it is through with an event.
type windowCalls struct {
	mu sync.Mutex
	q  []func(*app.Window)
}

func (c *windowCalls) add(f func(*app.Window)) {
	c.mu.Lock()
	c.q = append(c.q, f)
	c.mu.Unlock()
}

// run does them. The window's own loop calls it, holding nothing.
func (c *windowCalls) run(w *app.Window) {
	for {
		c.mu.Lock()
		if len(c.q) == 0 {
			c.q = nil
			c.mu.Unlock()
			return
		}
		f := c.q[0]
		c.q = c.q[1:]
		c.mu.Unlock()
		f(w)
	}
}

// tellWindow has f ask something of the main window, soon. Any goroutine.
func (a *App) tellWindow(f func(w *app.Window)) {
	a.winCalls.add(f)
	a.wake()
}

// tell is tellWindow for a conversation's own window.
func (w *ownWindow) tell(f func(*app.Window)) {
	w.calls.add(f)
	if ww := w.window(); ww != nil {
		go ww.Invalidate() // never inline: see App.Invalidate
	}
}
