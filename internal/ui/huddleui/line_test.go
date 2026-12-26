package huddleui

import (
	"testing"

	"github.com/some-du6e/clack/internal/huddle"
)

// A call that wasn't answered says so, and one that just ended says nothing.
func TestCallEndModal(t *testing.T) {
	m, ok := endedModal(&huddle.CallError{Title: "a", Text: "b"})
	if !ok || m.title != "a" || m.body != "b" {
		t.Errorf("%+v %v", m, ok)
	}
	if _, ok := endedModal(nil); ok {
		t.Error("a normal end shows a dialog")
	}
}
