// Package tabstops says what Tab takes for one stop: a bar of buttons, which
// the arrows go through (Slack's Toolbar and its tabs: a roving tabindex), and
// a list, whose rows the arrows go through and whose active row alone has its
// buttons in Tab's way. Whoever lays them out says so each frame, and the
// window reads it when a key comes (internal/ui/sections.go).
package tabstops

import (
	"image"
	"slices"

	"gioui.org/io/event"
)

// Bar is a row or a column of buttons. Its owner keeps it between frames.
type Bar struct {
	// Name tells the bars of the window's frame apart ("top", "rail", "strip").
	Name string
	// Before is what Tab gets to after the bar, when the bar is drawn after it.
	Before event.Tag

	tags []event.Tag
	last event.Tag // where the focus was last in it
	on   bool
}

// Begin starts the bar of this frame.
func (b *Bar) Begin() { b.tags = b.tags[:0] }

// Add puts a button at the bar's end. One that is off may be added: it doesn't
// take the focus, and is gone past.
func (b *Bar) Add(t event.Tag) { b.tags = append(b.tags, t) }

// End has the window count with the bar.
func (b *Bar) End() {
	if open && !b.on {
		b.on = true
		bars = append(bars, b)
	}
}

// Has reports whether t is one of its buttons.
func (b *Bar) Has(t event.Tag) bool { return slices.Contains(b.tags, t) }

// Note says that the focus is at t.
func (b *Bar) Note(t event.Tag) { b.last = t }

// Stop is where Tab gets to in the bar: where the focus was last, else its
// first button; of those that take the focus (can). nil: none does.
func (b *Bar) Stop(can func(event.Tag) bool) event.Tag {
	if b.last != nil && b.Has(b.last) && can(b.last) {
		return b.last
	}
	for _, t := range b.tags {
		if can(t) {
			return t
		}
	}
	return nil
}

// Step is the button by steps from t, past those that don't take the focus,
// and t itself at the bar's end. First and last of it: To.
func (b *Bar) Step(t event.Tag, by int, can func(event.Tag) bool) event.Tag {
	for i := slices.Index(b.tags, t) + by; i >= 0 && i < len(b.tags); i += by {
		if can(b.tags[i]) {
			return b.tags[i]
		}
	}
	return t
}

// To is the bar's first button, or its last.
func (b *Bar) To(end bool, can func(event.Tag) bool) event.Tag {
	if len(b.tags) == 0 {
		return nil
	}
	from, by := 0, 1
	if end {
		from, by = len(b.tags)-1, -1
	}
	if can(b.tags[from]) {
		return b.tags[from]
	}
	return b.Step(b.tags[from], by, can)
}

// List is a list with one focus of its own.
type List struct {
	Tag event.Tag
	// Row is the active row, or the one that is to be when the list takes the
	// focus, from the list's corner; empty: none.
	Row image.Rectangle
	// At is the row y is in, for what of it has the focus; nil: no row has
	// anything Tab goes to.
	At func(y int) image.Rectangle
}

var (
	bars  []*Bar
	lists []List
	skips []event.Tag
	open  bool // the window lays out (Reset, Done)
)

// AddList says where a list is.
func AddList(t event.Tag, row image.Rectangle, at func(y int) image.Rectangle) {
	if open {
		lists = append(lists, List{t, row, at})
	}
}

// Skip leaves t out: it takes the focus from a press, and isn't somewhere to
// go to.
func Skip(t event.Tag) {
	if open {
		skips = append(skips, t)
	}
}

// Reset starts a frame of the window, and Done ends it: what another one lays out,
// under the same frame lock (slackc.LockFrame), isn't its own.
func Reset() {
	open = true
	for _, b := range bars {
		b.on = false
	}
	clear(bars)
	clear(lists)
	clear(skips)
	bars, lists, skips = bars[:0], lists[:0], skips[:0]
}

// Done ends the frame. What it had can be read until the next one.
func Done() { open = false }

// Bars are this frame's.
func Bars() []*Bar { return bars }

// Lists are this frame's.
func Lists() []List { return lists }

// Skipped reports whether t was left out.
func Skipped(t event.Tag) bool { return slices.Contains(skips, t) }

// BarOf is the bar that has t, or nil.
func BarOf(t event.Tag) *Bar {
	for _, b := range bars {
		if b.Has(t) {
			return b
		}
	}
	return nil
}
