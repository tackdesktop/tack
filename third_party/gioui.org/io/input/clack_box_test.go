// SPDX-License-Identifier: Unlicense OR MIT

package input

import (
	"image"
	"testing"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/op"
	"gioui.org/op/clip"
)

// Clack patch (CLACK_PATCHES.md §78).
func TestBoxIn(t *testing.T) {
	var (
		r         Router
		ops       op.Ops
		row, two  int
		none, out int
	)
	area := func(at image.Rectangle, f func()) {
		defer clip.Rect(at).Push(&ops).Pop()
		f()
	}
	box := func(at image.Rectangle, c semantic.ClassOp) {
		area(at, func() {
			c.Add(&ops)
			semantic.SelectedOp(at.Min.X == 4).Add(&ops)
		})
	}
	area(image.Rect(0, 0, 100, 20), func() {
		event.Op(&ops, &row)
		area(image.Rect(2, 2, 60, 10), func() { box(image.Rect(4, 4, 20, 20), semantic.CheckBox) })
	})
	area(image.Rect(0, 20, 100, 40), func() {
		event.Op(&ops, &two)
		box(image.Rect(0, 20, 10, 30), semantic.RadioButton)
		box(image.Rect(20, 20, 30, 30), semantic.RadioButton)
	})
	area(image.Rect(0, 40, 100, 60), func() {
		event.Op(&ops, &none)
		box(image.Rect(0, 40, 10, 50), semantic.Button)
	})
	for _, tag := range []*int{&row, &two, &none, &out} { // somebody wants their events
		r.Source().Event(pointer.Filter{Target: tag, Kinds: pointer.Press})
	}
	r.Frame(&ops)
	if b, ok := r.Source().BoxIn(&row); !ok || b != (Box{At: image.Rect(4, 4, 20, 10), Class: semantic.CheckBox, On: true}) {
		t.Errorf("the box is %+v, %v", b, ok)
	}
	for name, tag := range map[string]*int{"two": &two, "none": &none, "not drawn": &out} {
		if b, ok := r.Source().BoxIn(tag); ok {
			t.Errorf("%s: %+v", name, b)
		}
	}
}
