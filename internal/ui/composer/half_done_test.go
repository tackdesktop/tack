package composer

import (
	"runtime"
	"testing"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// A message being changed counts until it's saved, canceled or dropped.
func TestHalfDone(t *testing.T) {
	runtime.GC() // other tests' edits
	if HalfDone() {
		t.Skip("another test's edit is still held")
	}
	h := &slickHost{th: theme.New(false)}
	c := NewEdit(h, core.Message{Channel: "C1", TS: "1.0"}, nil)
	if !HalfDone() {
		t.Error("an open edit doesn't count")
	}
	if c.finishEdit(); HalfDone() {
		t.Error("an edit that is over still counts")
	}
	runtime.KeepAlive(c)
}
