// SPDX-License-Identifier: Unlicense OR MIT

package app

import (
	"testing"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/system"
)

// endingTestDriver is a window whose events come from another goroutine, as on macOS:
// closing it takes it away at once, whatever the client is doing.
type endingTestDriver struct {
	driver
	cb   *callbacks
	loop *eventLoop
	wake chan struct{}
}

func (d *endingTestDriver) Event() event.Event { return d.loop.Event() }
func (d *endingTestDriver) Run(f func())       { d.loop.Run(f) }
func (d *endingTestDriver) Invalidate()        { d.loop.Invalidate() }
func (d *endingTestDriver) SetAnimating(bool)  {}
func (d *endingTestDriver) Configure([]Option) {}
func (d *endingTestDriver) Perform(system.Action) {
	d.cb.ProcessEvent(DestroyEvent{})
	d.loop.FlushEvents()
}

// Clack patch (CLACK_PATCHES.md §76): a client that closes its window while it is at an
// event gets the DestroyEvent next. Event saw no driver and made a window anew, which
// waited for the thread that was waiting to hand the DestroyEvent over: the app never
// quit (internal/ui TestMacOwnWindow, 2027-01-02).
func TestCloseWhileAtAnEvent(t *testing.T) {
	w := endingWindow(t)
	got := make(chan event.Event, 1)
	go func() {
		w.Invalidate()
		if e := w.Event(); !isWakeup(e, true) {
			t.Errorf("%T, want a wake-up", e)
		}
		w.Perform(system.ActionClose)
		got <- w.Event()
	}()
	select {
	case e := <-got:
		if _, ok := e.(DestroyEvent); !ok {
			t.Fatalf("%T, want the DestroyEvent", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no DestroyEvent")
	}
	if w.reader() != nil {
		t.Error("the window is still there for the next Event")
	}
}

// Clack patch (CLACK_PATCHES.md §77): what another goroutine asks of a window that goes
// meanwhile isn't done, where it was asked of no driver and took the app down.
func TestAskedAsItCloses(t *testing.T) {
	w := endingWindow(t)
	done := make(chan struct{}, 3)
	for range 2 {
		go func() { w.Perform(system.ActionClose); done <- struct{}{} }()
	}
	go func() { w.Option(Title("gone")); done <- struct{}{} }()
	wait := func(n int) {
		for range n {
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("something asked of the window never came back")
			}
		}
	}
	wait(2) // the first to close it is handing its DestroyEvent over
	if _, ok := w.Event().(DestroyEvent); !ok {
		t.Error("no DestroyEvent")
	}
	wait(1)
}

// endingWindow is a window over an endingTestDriver.
func endingWindow(t *testing.T) *Window {
	w := new(Window)
	d := &endingTestDriver{cb: &callbacks{w: w}, wake: make(chan struct{}, 8)}
	d.loop = newEventLoop(d.cb, func() { d.wake <- struct{}{} })
	d.cb.SetDriver(d)
	if e, ok := w.nextEvent(); ok { // from here on it may be invalidated
		t.Fatalf("an event before anything happened: %T", e)
	}
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go func() { // the system's thread
		for {
			select {
			case <-d.wake:
				d.loop.Wakeup()
				d.loop.FlushEvents()
			case <-stop:
				return
			}
		}
	}()
	return w
}
