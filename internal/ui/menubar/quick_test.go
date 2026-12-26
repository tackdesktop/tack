package menubar

import (
	"testing"
	"time"
)

// A line works in the menu now and in the one before, which may still be
// open, and no longer after that.
func TestQuickActs(t *testing.T) {
	ran := make(chan string, 4)
	list := func(s string) []Entry {
		return []Entry{{Title: "h", Header: true}, {Sep: true}, {Title: "more", Sub: []Entry{{Title: s, Do: func() { ran <- s }}}}}
	}
	quickSpec(quickStatus, list("a"))
	quick.mu.Lock()
	id := quick.next
	quick.mu.Unlock()
	wants := func(want string) {
		t.Helper()
		select {
		case got := <-ran:
			if got != want {
				t.Errorf("ran %q, want %q", got, want)
			}
		case <-time.After(200 * time.Millisecond):
			if want != "" {
				t.Errorf("nothing ran, want %q", want)
			}
		}
	}
	chooseQuick(id)
	wants("a")
	quickSpec(quickDock, list("dock"))
	chooseQuick(id)
	wants("a")
	quickSpec(quickStatus, list("b"))
	chooseQuick(id)
	wants("a")
	quickSpec(quickStatus, list("c"))
	chooseQuick(id)
	wants("")
	chooseQuick(id + 1)
	wants("dock")
	chooseQuick(0)
	wants("")
}
