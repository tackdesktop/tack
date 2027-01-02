package huddleui

import (
	"image"
	"image/color"
	"math"

	"gioui.org/f32"
	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/aloud"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// zoom is HuddleScreenshareZoomViewer: a shared screen from 1 to 3 times its
// size. The wheel moves it, with Ctrl or ⌘, or a pinch, it zooms about the
// pointer, a drag pans, and so do the arrows; + and - go by a tenth, 0 back to all of it.
type zoom struct {
	of      string // whose video it is set for
	by      float32
	pan     f32.Point // of the middle, in pixels
	box     image.Point
	down    bool
	moved   bool
	at      f32.Point
	press   f32.Point
	slide   gesture.Drag
	sliding bool
	keyed   bool // a key was pressed
}

const (
	zoomMax  = 3
	zoomSens = .01
)

// set zooms to by about the point p from the middle.
func (z *zoom) set(by float32, p f32.Point) {
	was := z.scale()
	z.by = max(1, min(by, zoomMax))
	k := (was - z.by) / was
	z.move(p.Sub(z.pan).Mul(k))
}

func (z *zoom) move(d f32.Point) {
	z.pan = z.pan.Add(d)
	m := layout.FPt(z.box).Mul((z.scale() - 1) / 2)
	z.pan.X = max(-m.X, min(z.pan.X, m.X))
	z.pan.Y = max(-m.Y, min(z.pan.Y, m.Y))
}

func (z *zoom) scale() float32 { return max(1, z.by) }

// level is the slider's, 0 to 1.
func (z *zoom) level() float32 { return (z.scale() - 1) / (zoomMax - 1) }

// step zooms by a tenth, on tenths.
func (z *zoom) step(d float32) {
	z.set(float32(math.Round(float64(z.scale()+d)*10)/10), z.pan)
}

// layout draws img in sz and reports a click on it.
func (z *zoom) layout(gtx C, w *window, of string, img paint.ImageOp, sz image.Point, rad int) (clicked bool) {
	if z.of != of {
		z.of, z.by, z.pan, z.down = of, 1, f32.Point{}, false
	}
	if z.box != sz {
		z.box = sz
		z.move(f32.Point{})
	}
	far := pointer.ScrollRange{Min: math.MinInt32, Max: math.MaxInt32}
	for {
		e, ok := gtx.Event(
			pointer.Filter{Target: z, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Scroll, ScrollX: far, ScrollY: far, Pinch: true},
			key.FocusFilter{Target: z},
			key.Filter{Focus: z, Name: "+", Optional: key.ModShift}, key.Filter{Focus: z, Name: "=", Optional: key.ModShift},
			key.Filter{Focus: z, Name: "-"}, key.Filter{Focus: z, Name: "0"}, key.Filter{Focus: z, Name: key.NameSpace},
			key.Filter{Focus: z, Name: key.NameUpArrow, Optional: key.ModShift}, key.Filter{Focus: z, Name: key.NameDownArrow, Optional: key.ModShift},
			key.Filter{Focus: z, Name: key.NameLeftArrow, Optional: key.ModShift}, key.Filter{Focus: z, Name: key.NameRightArrow, Optional: key.ModShift})
		if !ok {
			break
		}
		switch e := e.(type) {
		case pointer.Event:
			switch e.Kind {
			case pointer.Press:
				z.down, z.moved = e.Buttons.Contain(pointer.ButtonPrimary) || e.Source == pointer.Touch, false
				z.at, z.press = e.Position, e.Position
				gtx.Execute(key.FocusCmd{Tag: z})
			case pointer.Drag:
				if !z.down {
					continue
				}
				if d := e.Position.Sub(z.press); !z.moved && max(d.X, -d.X, d.Y, -d.Y) > float32(gtx.Dp(3)) {
					z.moved = true
				}
				if z.moved {
					z.move(e.Position.Sub(z.at))
				}
				z.at = e.Position
			case pointer.Release:
				clicked = clicked || z.down && !z.moved
				z.down = false
			case pointer.Cancel:
				z.down = false
			case pointer.Scroll:
				if e.Modifiers.Contain(key.ModCtrl) || e.Modifiers.Contain(key.ModCommand) {
					dy := float64(e.Scroll.Y / max(gtx.Metric.PxPerDp, .1))
					z.set(z.scale()*float32(math.Pow(1-zoomSens, dy)), e.Position.Sub(layout.FPt(sz).Div(2)))
				} else {
					z.move(e.Scroll.Mul(-1))
				}
			}
		case key.Event:
			if e.State != key.Press {
				continue
			}
			z.keyed = true
			d := float32(gtx.Dp(50))
			if e.Modifiers.Contain(key.ModShift) {
				d *= 6
			}
			switch e.Name {
			case "+", "=":
				z.step(.1)
			case "-":
				z.step(-.1)
			case "0", key.NameSpace:
				z.set(1, f32.Point{})
			case key.NameUpArrow:
				z.move(f32.Pt(0, d))
			case key.NameDownArrow:
				z.move(f32.Pt(0, -d))
			case key.NameLeftArrow:
				z.move(f32.Pt(d, 0))
			case key.NameRightArrow:
				z.move(f32.Pt(-d, 0))
			}
		}
	}
	defer clip.UniformRRect(image.Rectangle{Max: sz}, rad).Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, z)
	switch {
	case z.scale() > 1 && z.down:
		pointer.CursorGrabbing.Add(gtx.Ops)
	case z.scale() > 1:
		pointer.CursorGrab.Add(gtx.Ops)
	case w.popout == "": // a click does something
		pointer.CursorPointer.Add(gtx.Ops)
	}
	mid := layout.FPt(sz).Div(2)
	t := f32.Affine2D{}.Scale(mid, f32.Pt(z.scale(), z.scale())).Offset(z.pan)
	defer op.Affine(t).Push(gtx.Ops).Pop()
	fit(gtx, img, sz, 0)
	return clicked
}

// bar is HuddleScreenshareZoomControl, ending at x: back to all of it, smaller,
// the slider, larger. It returns where it starts.
func (z *zoom) bar(gtx C, w *window, x, top, h int) int {
	b := image.Pt(h, h)
	btn := func(id, icon, tip string, on bool, do func()) {
		x -= b.X
		cl, p := w.click(id), image.Pt(x, top)
		if cl.Clicked(gtx) && on {
			do()
			gtx.Execute(op.InvalidateCmd{})
		}
		at(gtx, p, b, func(gtx C) D {
			return button(gtx, cl, b, nil, func(gtx C) D {
				ink := hudWhite
				switch {
				case !on:
					ink = theme.WithAlpha(hudWhite, 0x66)
				case cl.Hovered():
					ink = theme.WithAlpha(hudWhite, 0xb3)
				}
				iconAt(gtx, b, icon, 20, ink)
				aloud.Unusable(gtx.Ops, b, !on)
				aloud.Stands(gtx.Ops, b, tip)
				return D{}
			})
		})
		if cl.Hovered() {
			w.hintBelow(tip, image.Rectangle{Min: p, Max: p.Add(b)})
		}
	}
	btn("zoom-in", "plus", nsHuddles.T("Zoom in"), z.scale() < zoomMax, func() { z.step(.1) })
	x -= gtx.Dp(72)
	z.slider(gtx, w, image.Rect(x, top, x+gtx.Dp(72), top+h))
	btn("zoom-out", "minus", nsHuddles.T("Zoom out"), z.scale() > 1, func() { z.step(-.1) })
	btn("zoom-reset", "collapse-vertical", nsHuddles.T("Reset zoom"), z.scale() > 1, func() { z.set(1, f32.Point{}) })
	return x
}

func (z *zoom) slider(gtx C, w *window, r image.Rectangle) {
	knob := gtx.Dp(12)
	span := float32(r.Dx() - knob)
	for {
		e, ok := z.slide.Update(gtx.Metric, gtx.Source, gesture.Horizontal)
		if !ok {
			break
		}
		switch e.Kind {
		case pointer.Press, pointer.Drag:
			z.sliding = true
			z.set(1+(zoomMax-1)*max(0, min(1, (e.Position.X-float32(knob)/2)/span)), z.pan)
			gtx.Execute(op.InvalidateCmd{})
		case pointer.Release, pointer.Cancel:
			z.sliding = false
		}
	}
	says := itoa(int(math.Round(float64(z.level()*100)))) + "%"
	at(gtx, r.Min, r.Size(), func(gtx C) D {
		defer clip.Rect{Max: r.Size()}.Push(gtx.Ops).Pop()
		z.slide.Add(gtx.Ops)
		pointer.CursorPointer.Add(gtx.Ops)
		mid, th := r.Dy()/2, gtx.Dp(4)
		k := int(span * z.level())
		theme.RRect(gtx, image.Rect(0, mid-th/2, r.Dx(), mid-th/2+th), th/2, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0x4d})
		theme.RRect(gtx, image.Rect(0, mid-th/2, k+knob/2, mid-th/2+th), th/2, hudWhite)
		theme.RRect(gtx, image.Rect(k, mid-knob/2, k+knob, mid-knob/2+knob), knob/2, hudWhite)
		// a step of a screen reader is a click along the area: the knob's half at each end
		// has no value of its own
		defer op.Offset(image.Pt(knob/2, 0)).Push(gtx.Ops).Pop()
		aloud.Slider(gtx.Ops, image.Pt(r.Dx()-knob, r.Dy()), i18n.L("Zoom"), says, float64(z.level()))
		return D{}
	})
	if z.sliding {
		w.hintBelow(says, r)
	}
}
