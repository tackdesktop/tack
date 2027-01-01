package input

import (
	"image"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/op"
	"gioui.org/op/clip"
)

// A pinch reaches who asks for it, past what is over it, and scrolls nothing else.
func TestPinch(t *testing.T) {
	var ops op.Ops
	var r Router
	list, zoomed := new(int), new(int)
	all := pointer.ScrollRange{Min: -1000, Max: 1000}
	filters := []event.Filter{
		pointer.Filter{Target: list, Kinds: pointer.Scroll, ScrollY: all},
		pointer.Filter{Target: zoomed, Kinds: pointer.Scroll, ScrollY: all, Pinch: true},
	}
	got := func() (out []pointer.Event) {
		for {
			e, ok := r.Event(filters...)
			if !ok {
				return out
			}
			if e, ok := e.(pointer.Event); ok && e.Kind == pointer.Scroll {
				out = append(out, e)
			}
		}
	}
	got()
	area := clip.Rect(image.Rect(0, 0, 100, 100)).Push(&ops)
	event.Op(&ops, zoomed)
	event.Op(&ops, list)
	area.Pop()
	r.Frame(&ops)
	r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(50, 50), Scroll: f32.Pt(0, -20), Pinch: true})
	if es := got(); len(es) != 1 || !es[0].Pinch || es[0].Scroll.Y != -20 {
		t.Errorf("a pinch: %+v", es)
	}
	r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(50, 50), Scroll: f32.Pt(0, -20)})
	if es := got(); len(es) == 0 || es[0].Pinch {
		t.Errorf("the wheel: %+v", es)
	}
}
