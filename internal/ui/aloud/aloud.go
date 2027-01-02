// Package aloud gives what is on screen its words, for a screen reader.
//
// The window is one picture to the system. Gio keeps a tree of the areas in it
// that can be clicked, and this puts words in that tree: the text that is drawn,
// and the hint a button shows under the pointer. It does so only while somebody
// has it read to them.
package aloud

import (
	"image"
	"strings"
	"sync/atomic"

	"gioui.org/io/semantic"
	"gioui.org/op"
	"gioui.org/op/clip"
)

var (
	on  atomic.Bool
	gen atomic.Uint32
)

// On is whether a screen reader is at work.
func On() bool { return on.Load() }

// Set says that one is, or that it stopped. What is drawn next has its words.
func Set(v bool) {
	if on.Swap(v) != v {
		gen.Add(1)
	}
}

// Gen changes with On: what is kept drawn from before has no words.
func Gen() uint32 { return gen.Load() }

// Voice is what the system says something with.
var Voice func(text string)

// Announce has the screen reader at work say text by itself: what came, what was
// done. Any goroutine.
func Announce(text string) {
	if text = strings.TrimSpace(text); text != "" && On() && Voice != nil {
		Voice(text)
	}
}

// Say has the area of size sz at the current origin read as what.
func Say(ops *op.Ops, sz image.Point, what string) {
	if !On() {
		return
	}
	if what != row {
		what = strings.TrimSpace(what)
	}
	if what != "" {
		defer clip.Rect{Max: sz}.Push(ops).Pop()
		semantic.LabelOp(what).Add(ops)
	}
}

// row is the label of an area that is read as one thing.
const row = "\x1e"

// field is before what is written in a field, "1" first in the one being typed in.
const field = "\x1d"

// Written tells what is written in the field of size sz at the current origin.
func Written(ops *op.Ops, sz image.Point, text string, focused bool) {
	if On() {
		at := "0"
		if focused {
			at = "1"
		}
		defer clip.Rect{Max: sz}.Push(ops).Pop()
		semantic.LabelOp(field + at + text).Add(ops)
	}
}

// prose is before the words of a text that can be selected, and so takes clicks,
// but isn't a button.
const prose = "\x1f"

// Prose is Say for such a text.
func Prose(ops *op.Ops, sz image.Point, what string) {
	if what = strings.TrimSpace(what); what != "" {
		Say(ops, sz, prose+what)
	}
}

// Row has all that was drawn in the area of size sz at the current origin read
// together: a message, with who wrote it and when. What can be clicked in it is
// there on its own too.
func Row(ops *op.Ops, sz image.Point) { Say(ops, sz, row) }

// also is before words that are read after the button's own.
const also = "\x1a"

// Also is Say for what there is to tell about a button besides its name.
func Also(ops *op.Ops, sz image.Point, what string) { Say(ops, sz, also+what) }

// state is before how a button is: what kind it is, then "1" where it is on.
const state = "\x1b"

// Checked tells whether the box or the switch at the current origin is on. Draw it
// in its button.
func Checked(ops *op.Ops, sz image.Point, on bool) { tell(ops, sz, "c", on) }

// Chosen is Checked for one choice among others.
func Chosen(ops *op.Ops, sz image.Point, on bool) { tell(ops, sz, "r", on) }

// Current tells that the button is of what is open: a tab, a conversation.
func Current(ops *op.Ops, sz image.Point, on bool) {
	if on {
		tell(ops, sz, "s", on)
	}
}

// Reached tells that the keys are on what was drawn in the area: the reader goes there
// and says it. It may be the button of the area or the whole Row.
func Reached(ops *op.Ops, sz image.Point, on bool) {
	if on {
		tell(ops, sz, "f", on)
	}
}

func tell(ops *op.Ops, sz image.Point, what string, on bool) {
	if on {
		what += "1"
	}
	Say(ops, sz, state+what)
}

// Hint is Say for what an area does, read where it has no words of its own.
func Hint(ops *op.Ops, sz image.Point, what string) {
	if !On() {
		return
	}
	if what = strings.TrimSpace(what); what != "" {
		defer clip.Rect{Max: sz}.Push(ops).Pop()
		semantic.DescriptionOp(what).Add(ops)
	}
}
