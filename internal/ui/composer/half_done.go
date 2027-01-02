package composer

import (
	"slices"
	"sync"
	"weak"
)

// unkept are the places where somebody may be writing what nothing keeps a copy of.
// It holds them weakly: a view may drop one without saving or canceling.
var unkept struct {
	sync.Mutex
	l []func() (there, holds bool)
}

// Unkept adds p to them, once for each p; holds is whether there is something in it. UI
// goroutine, as HalfDone.
func Unkept[T any](p *T, holds func(*T) bool) {
	w := weak.Make(p)
	unkept.Lock()
	defer unkept.Unlock()
	unkept.l = append(slices.DeleteFunc(unkept.l, func(f func() (bool, bool)) bool { there, _ := f(); return !there }),
		func() (bool, bool) {
			p := w.Value()
			return p != nil, p != nil && holds(p)
		})
}

// HalfDone is whether somebody is in the middle of what isn't kept as a draft: changing a
// message, recording one, or writing in a field of a page or of a message's card.
func HalfDone() bool {
	livePops.Lock()
	recording := len(livePops.m) > 0
	livePops.Unlock()
	if recording || editsLeft() {
		return true
	}
	unkept.Lock()
	defer unkept.Unlock()
	return slices.ContainsFunc(unkept.l, func(f func() (bool, bool)) bool { _, holds := f(); return holds })
}

// wrote notes that somebody changed what is in the editor.
func (e *Editor) wrote() {
	e.dirty = true
	if !e.kept && !e.noted {
		e.noted = true
		Unkept(e, func(e *Editor) bool { return e.dirty && !e.Empty() })
	}
}

// Kept says that what is written here is kept by the editor's owner, or that the owner
// tells of it (Unkept).
func (e *Editor) Kept() { e.kept = true }

// Changed is whether somebody changed what SetDoc put in.
func (e *Editor) Changed() bool { return e.dirty }

// Closed says that what is written here was saved or given up: the editor may outlive its
// view, held by what remembers the last field with the focus.
func (e *Editor) Closed() { e.dirty = false }
