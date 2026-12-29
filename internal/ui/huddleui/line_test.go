package huddleui

import (
	"testing"

	"github.com/some-du6e/clack/internal/huddle"
)

// A call that failed says why. One that ended, or that nobody answered, just
// closes.
func TestCallEndModal(t *testing.T) {
	m, ok := endedModal(&huddle.CallError{Title: "a", Text: "b"})
	if !ok || m.title != "a" || m.body != "b" {
		t.Errorf("%+v %v", m, ok)
	}
	for _, err := range []error{nil, huddle.ErrNoAnswer} {
		if _, ok := endedModal(err); ok {
			t.Errorf("%v shows a dialog", err)
		}
	}
}
