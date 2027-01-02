// Package aloud gives what is on screen its words, for a screen reader.
//
// The window is one picture to the system. Gio keeps a tree of the areas in it
// that can be clicked, and this puts words in that tree: the text that is drawn,
// and the hint a button shows under the pointer. It does so only while somebody
// has it read to them.
package aloud

import (
	"image"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode"
	"weak"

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
	if text = strings.TrimSpace(plain(text)); text != "" && On() && Voice != nil {
		Voice(text)
	}
}

// Say has the area of size sz at the current origin read as what.
func Say(ops *op.Ops, sz image.Point, what string) {
	if !On() {
		return
	}
	if what = strings.TrimSpace(plain(what)); what != "" {
		mark(ops, sz, what)
	}
}

// mark labels the area of size sz at the current origin. What a label is for is told by
// the control character it begins with, so words get in one through plain.
func mark(ops *op.Ops, sz image.Point, label string) {
	defer clip.Rect{Max: sz}.Push(ops).Pop()
	semantic.LabelOp(label).Add(ops)
}

// Plain is text as a label that isn't of this package can have it: one that began with
// a control character would be taken for a mark.
func Plain(text string) string { return plain(text) }

// plain is text without control characters: somebody may have sent one in a message.
func plain(text string) string {
	control := func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }
	if strings.IndexFunc(text, control) < 0 {
		return text
	}
	return strings.Map(func(r rune) rune {
		if control(r) {
			return -1
		}
		return r
	}, text)
}

// row is the label of an area that is read as one thing.
const row = "\x1e"

// field is before what is written in a field, "1" first in the one being typed in.
const field = "\x1d"

// Written tells what is written in the field of size sz at the current origin. of is
// the editor and name is what it is called, "" where only its placeholder says it: that
// is still its name once the placeholder is gone.
func Written[T any](ops *op.Ops, sz image.Point, of *T, name, text string, focused bool) {
	if On() {
		at := "0"
		if focused {
			at = "1"
		}
		mark(ops, sz, field+at+strconv.Itoa(fields.number(weak.Make(of)))+field+plain(name)+field+plain(text))
	}
}

// prose is before the words of a text that can be selected, and so takes clicks,
// but isn't a button.
const prose = "\x1f"

// Prose is Say for such a text.
func Prose(ops *op.Ops, sz image.Point, what string) {
	if !On() {
		return
	}
	if what = strings.TrimSpace(plain(what)); what != "" {
		mark(ops, sz, prose+what)
	}
}

// Row has all that was drawn in the area of size sz at the current origin read
// together: a message, with who wrote it and when. What can be clicked in it is
// there on its own too.
func Row(ops *op.Ops, sz image.Point) { RowOf(ops, sz, "") }

// RowOf is Row for what has an id of its own: the reader knows it by that when the
// list goes up and its words change.
func RowOf(ops *op.Ops, sz image.Point, id string) {
	if On() {
		mark(ops, sz, row+id)
	}
}

// also is before words that are read after the button's own.
const also = "\x1a"

// Also is Say for what there is to tell about a button besides its name.
func Also(ops *op.Ops, sz image.Point, what string) {
	if On() {
		mark(ops, sz, also+plain(what))
	}
}

// state is before how a button is: what kind it is, then "1" where it is on.
const state = "\x1b"

// Checked tells whether the box or the switch at the current origin is on. Draw it
// in its button.
func Checked(ops *op.Ops, sz image.Point, on bool) {
	box(ops, sz, semantic.CheckBox, on)
	tell(ops, sz, "c", on)
}

// Chosen is Checked for one choice among others.
func Chosen(ops *op.Ops, sz image.Point, on bool) {
	box(ops, sz, semantic.RadioButton, on)
	tell(ops, sz, "r", on)
}

// box says what the area is, whether somebody has it read or not: the focus shows around
// it, and Tab and the arrows go by it (Source.BoxIn).
func box(ops *op.Ops, sz image.Point, class semantic.ClassOp, on bool) {
	defer clip.Rect{Max: sz}.Push(ops).Pop()
	class.Add(ops)
	semantic.SelectedOp(on).Add(ops)
}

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
	if !On() {
		return
	}
	if on {
		what += "1"
	}
	mark(ops, sz, state+what)
}

// press is before the name of a Part, and slider before what a Slider is: how far along,
// its name and its value.
const (
	press  = "\x18"
	slider = "\x17"
)

// Part has an area read as the button name, whatever words are drawn in it: where what
// takes the clicks is bigger than it and has others, or where they aren't its name. Draw
// it over what takes them.
func Part(ops *op.Ops, sz image.Point, name string) {
	if On() {
		mark(ops, sz, press+plain(name))
	}
}

// Slider is Part for what goes from one end of the area to the other: along is where it
// is, from 0 to 1, and value is how that is said. A step of the reader is a click a bit
// further on.
func Slider(ops *op.Ops, sz image.Point, name, value string, along float64) {
	if On() {
		along = min(max(along, 0), 1)
		mark(ops, sz, slider+strconv.FormatFloat(along, 'f', 3, 64)+slider+plain(name)+slider+plain(value))
	}
}

// off is the label of a button that can't be used now.
const off = "\x19"

// Unusable has what is drawn in the area read as a button that can't be used now,
// which is why it takes no clicks.
func Unusable(ops *op.Ops, sz image.Point, now bool) {
	if now && On() {
		mark(ops, sz, off)
	}
}

// Hint is Say for what an area does, read where it has no words of its own.
func Hint(ops *op.Ops, sz image.Point, what string) {
	if !On() {
		return
	}
	if what = strings.TrimSpace(plain(what)); what != "" {
		defer clip.Rect{Max: sz}.Push(ops).Pop()
		semantic.DescriptionOp(what).Add(ops)
	}
}
