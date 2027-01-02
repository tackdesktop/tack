// SPDX-License-Identifier: Unlicense OR MIT

package input

import (
	"image"

	"gioui.org/io/event"
	"gioui.org/io/semantic"
)

// Box is a check box, a radio button or a switch, as a button has it.
type Box struct {
	At    image.Rectangle // what of it showed, in the window
	Class semantic.ClassOp
	On    bool
}

// BoxIn is a Clack patch (CLACK_PATCHES.md §78): the box drawn in the area of tag in the
// last frame, by the class its own area has. A button with more than one of them, or none,
// has no box.
func (s Source) BoxIn(tag event.Tag) (b Box, ok bool) {
	if s.r == nil {
		return b, false
	}
	q := s.r
	h, found := q.handlers[tag]
	if !found || h.pointer.areaPlusOne <= 0 || h.pointer.areaPlusOne > len(q.pointer.queue.areas) {
		return b, false
	}
	areas := q.pointer.queue.areas
	n := 0
	var walk func(i int)
	walk = func(i int) {
		for c := areas[i].firstChild; c != -1; c = areas[c].sibling {
			switch is := areas[c].semantic.content; is.class {
			case semantic.CheckBox, semantic.RadioButton, semantic.Switch:
				n++
				b = Box{At: q.pointer.queue.ClipFor(c, areas[c].bounds()), Class: is.class, On: is.selected}
			default:
				walk(c)
			}
		}
	}
	walk(h.pointer.areaPlusOne - 1)
	return b, n == 1
}
