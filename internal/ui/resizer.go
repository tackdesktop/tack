package ui

// colResizer is the pointer side of Slack's BaseResizer (client-boot-shared
// 7M48), shared by the sidebar, wide sidebar, secondary pane and split
// view handles.
//
// BaseResizer listens for mousemove and mouseup on the document, not the
// handle: once a press lands on the 8px strip, every move anywhere in the
// window (and, with the button held, outside it) resizes the column until
// the button comes up, and a fixed .p-resizer-overlay (z-index 999,
// cursor col-resize) covers the page meanwhile. In Gio that is a grab:
// the press executes pointer.GrabCmd, so the handle alone keeps getting
// Drag events wherever the pointer goes, other handlers can't steal the
// gesture, and the Release reaches it even outside the window.
//
// The handle sits on the edge it moves, so the events are read in the
// frame of the gtx it is laid out in (its area is clipped there, not
// offset): a position means the same thing whichever frame the edge was
// drawn at. Callers read the events (next) before they size their
// columns, then draw the handle (area), so a drag shows in the frame it
// arrives in.
//
// Tab reaches it (includeInTabOrder) and the arrows move it by 10px, with no
// stop at the default width. Home closes the Home sidebar, which the arrow to
// the right opens again; Slack's other columns ignore it, here they go to
// their narrowest. The edge is lit while the pointer is on it, after
// .p-resizer:after's .15s, and at once while it is dragged or has the focus.

import (
	"image"
	"image/color"
	"math"
	"slices"
	"strconv"
	"time"

	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"

	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/aloud"
	"github.com/some-du6e/clack/internal/ui/theme"
)

const (
	resizeStep = 10                     // dp: BaseResizer's step, for a key
	resizeWait = 150 * time.Millisecond // .p-resizer:after's transition and its delay
)

// resizeLit is .p-resizer:after's color, sk_highlight_accent in both themes.
var resizeLit = color.NRGBA{R: 29, G: 155, B: 209, A: 255}

type colResizer struct {
	drag gesture.Drag
	// edge is the column edge the handle was last drawn at, px in its
	// gtx's frame; off the press's distance from it
	edge int
	off  float32
	// click counts the handle's presses by the platform's rule, as
	// gesture.Click counts (Gio patch 48): a double click is onReset's
	// dblclick, and reset holds until its release (no drag follows). A
	// drag ends the run, so a press right after one is a new drag: in
	// Chromium a double click can't follow a drag
	click  gesture.ClickRun
	reset  bool
	active bool // a press is being dragged (BaseResizer allowDragEvents)
	drawn  bool // area ran this frame (live)
	shown  bool // and in the last whole one

	name  string // what it was drawn as (resizeSpan)
	moved bool   // a key moved it: resizeEnd is next
	steps int    // how many a screen reader asked for, to the right

	hover gesture.Hover
	over  bool      // the pointer is on it
	since time.Time // since when it is, or isn't
	from  float32   // how lit it was then
	lit   float32   // and is, from 0 to 1
}

// resizeSpan is the column a handle resizes: its name, and its width between
// the least and the most, in dp.
type resizeSpan struct {
	name       string
	at, lo, hi float32
	shut       bool // it is closed
	stays      bool // it can't be (canBeCollapsed false)
	wide       bool // its line is 2px, in the gap before the card (--split)
}

// says is the input's aria-valuetext: the steps from the narrowest.
func (s resizeSpan) says() string {
	if s.shut {
		return i18n.L("0, fully collapsed")
	}
	step := func(w float32) int { return int(math.Floor(float64(w)/resizeStep)) * resizeStep }
	n := strconv.Itoa((step(s.at)-int(s.lo))/resizeStep + 1)
	switch {
	case s.at >= s.hi:
		return i18n.F("{value}, fully expanded", "value", n)
	case s.stays && s.at <= s.lo:
		return i18n.F("{value}, minimum width", "value", n)
	}
	return n
}

type resizeKind uint8

const (
	resizeNone  resizeKind = iota
	resizeStart            // a press (onResizeStart)
	resizeReset            // a double click (onReset)
	resizeMove             // the edge follows the pointer to pos
	resizeEnd              // the button came up after a press (onResizeEnd)
	resizeLeast            // Home
	resizeOpen             // End
)

// resizeEvent is one of the handle's events; pos is the edge's new
// position (px, the handle's gtx frame) for resizeMove.
type resizeEvent struct {
	kind resizeKind
	pos  float32
	key  bool // by the keyboard: it doesn't stop at the default width
}

// pressed is next for the keys, and for a screen reader's steps.
func (r *colResizer) pressed(gtx layout.Context) (resizeEvent, bool) {
	if r.moved {
		r.moved = false
		return resizeEvent{kind: resizeEnd, key: true}, true
	}
	by := func(n int) (resizeEvent, bool) {
		r.edge, r.moved = r.edge+n*gtx.Dp(resizeStep), true
		return resizeEvent{kind: resizeMove, pos: float32(r.edge), key: true}, true
	}
	if n := r.steps; n != 0 {
		r.steps = 0
		return by(n)
	}
	for {
		e, ok := gtx.Event(key.FocusFilter{Target: &r.drag},
			key.Filter{Focus: &r.drag, Name: key.NameLeftArrow}, key.Filter{Focus: &r.drag, Name: key.NameDownArrow},
			key.Filter{Focus: &r.drag, Name: key.NameRightArrow}, key.Filter{Focus: &r.drag, Name: key.NameUpArrow},
			key.Filter{Focus: &r.drag, Name: key.NameHome, Optional: key.ModShortcut}, key.Filter{Focus: &r.drag, Name: key.NameEnd, Optional: key.ModShortcut})
		if !ok {
			return resizeEvent{}, false
		}
		k, ok := e.(key.Event)
		if !ok || k.State != key.Press {
			continue
		}
		switch k.Name {
		case key.NameLeftArrow, key.NameDownArrow:
			return by(-1)
		case key.NameRightArrow, key.NameUpArrow:
			return by(1)
		case key.NameHome:
			r.moved = true
			return resizeEvent{kind: resizeLeast, key: true}, true
		case key.NameEnd:
			return resizeEvent{kind: resizeOpen, key: true}, true
		}
	}
}

// next returns the handle's next event since the last frame.
func (r *colResizer) next(gtx layout.Context) (resizeEvent, bool) {
	if e, ok := r.pressed(gtx); ok {
		return e, true
	}
	for {
		e, ok := r.drag.Update(gtx.Metric, gtx.Source, gesture.Horizontal)
		if !ok {
			return resizeEvent{}, false
		}
		switch e.Kind {
		case pointer.Press:
			// take the pointer now, not after the touch slop: nothing else
			// sees this gesture until the release
			gtx.Execute(pointer.GrabCmd{Tag: &r.drag, ID: e.PointerID})
			if r.click.Press(gtx.Source, e) == 2 { // Chromium's dblclick: a click whose detail is 2
				r.reset, r.active = true, false
				return resizeEvent{kind: resizeReset}, true
			}
			r.reset, r.active = false, true
			r.off = e.Position.X - float32(r.edge)
			return resizeEvent{kind: resizeStart}, true
		case pointer.Drag:
			r.click.Dragged(e)
			if r.reset || !r.active {
				continue
			}
			return resizeEvent{kind: resizeMove, pos: e.Position.X - r.off}, true
		case pointer.Release, pointer.Cancel:
			if e.Kind == pointer.Release {
				r.click.Released(e)
			} else {
				r.click.Cancelled()
			}
			r.reset = false
			if !r.active {
				continue
			}
			r.active = false
			return resizeEvent{kind: resizeEnd}, true
		}
	}
}

// dragging reports a press being dragged.
func (r *colResizer) dragging() bool { return r.active }

// area registers the handle: hit, its strip, and edge, the column edge
// it was drawn for, both in gtx's frame.
func (r *colResizer) area(gtx layout.Context, hit image.Rectangle, edge int, of resizeSpan) {
	r.edge, r.drawn, r.name = edge, true, of.name
	if lit := r.shade(gtx); lit > 0 {
		one, x := max(1, gtx.Dp(1)), (hit.Min.X+hit.Max.X)/2
		line := image.Rect(x-one, hit.Min.Y, x+2*one, hit.Max.Y) // with its ring
		if of.wide {
			line.Min.X, line.Max.X = x-3*one, x+one
		}
		theme.Fill(gtx, line, theme.WithAlpha(resizeLit, uint8(lit*255+.5)))
	}
	defer clip.Rect(hit).Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &r.drag)
	pointer.CursorColResize.Add(gtx.Ops)
	func() {
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
		defer clip.Rect(hit).Push(gtx.Ops).Pop()
		r.hover.Add(gtx.Ops)
		pointer.CursorColResize.Add(gtx.Ops)
	}()
	if aloud.On() {
		defer op.Offset(hit.Min).Push(gtx.Ops).Pop()
		aloud.Slider(gtx.Ops, hit.Size(), i18n.L(of.name), of.says(), float64((of.at-of.lo)/max(of.hi-of.lo, 1)))
		aloud.Reached(gtx.Ops, hit.Size(), gtx.Focused(&r.drag))
	}
}

// shade is how lit the handle's edge is now, from 0 to 1.
func (r *colResizer) shade(gtx layout.Context) float32 {
	over := r.hover.Update(gtx.Source)
	if r.active || gtx.Focused(&r.drag) {
		r.over, r.since, r.from, r.lit = over, gtx.Now, 1, 1
		return 1
	}
	if over != r.over || r.since.IsZero() {
		r.over, r.since, r.from = over, gtx.Now, r.lit
	}
	to := float32(0)
	if over {
		to = 1
	}
	if r.lit == to {
		return to
	}
	d := gtx.Now.Sub(r.since) - resizeWait
	r.lit = r.from + (to-r.from)*min(max(float32(d)/float32(resizeWait), 0), 1)
	if d < 0 {
		gtx.Execute(op.InvalidateCmd{At: r.since.Add(resizeWait)})
	} else if r.lit != to {
		gtx.Execute(op.InvalidateCmd{})
	}
	return r.lit
}

// resizers are the window's handles.
func (a *App) resizers() []*colResizer {
	return []*colResizer{&a.sidebar.rz, &a.sbWide.rz, &a.sbXWide.rz, &a.secondary.rz, &a.split.rz}
}

// resizer is the handle on screen a screen reader calls name.
func (a *App) resizer(name string) *colResizer {
	for _, r := range a.resizers() {
		if r.shown && i18n.L(r.name) == name {
			return r
		}
	}
	return nil
}

// sayResizers keeps the names of the handles on screen where the reading of any window
// has them (accessItems).
func (a *App) sayResizers() {
	if !aloud.On() {
		return
	}
	var names []string
	for _, r := range a.resizers() {
		if r.shown {
			names = append(names, i18n.L(r.name))
		}
	}
	if was := a.resizerNames.Load(); was == nil || !slices.Equal(*was, names) {
		a.resizerNames.Store(&names)
	}
}

// stepResizer has the column of the handle called name a step wider, or narrower.
func (a *App) stepResizer(name string, wider bool) {
	r := a.resizer(name)
	if r == nil {
		return
	}
	if wider == (r == &a.secondary.rz || r == &a.split.rz) { // these grow to the left
		r.steps--
	} else {
		r.steps++
	}
	a.Invalidate()
}

// live reports a drag whose handle this frame drew, once per frame (it
// clears the mark). A handle that wasn't drawn ends its drag: Gio drops
// its handler without an event (a Cancel comes only if it returns).
func (r *colResizer) live() bool {
	if r.shown = r.drawn; !r.drawn {
		r.active, r.lit, r.over = false, 0, false
	}
	r.drawn = false
	return r.active
}

// resizeOverlay is .p-resizer-overlay while a handle is dragged: the
// col-resize cursor over the whole window. Laid out last; it passes
// everything through (the handle's grab already has the pointer).
func (a *App) resizeOverlay(gtx layout.Context) {
	sb, sec, sp := a.sidebar.rz.live(), a.secondary.rz.live(), a.split.rz.live()
	wide, xwide := a.sbWide.rz.live(), a.sbXWide.rz.live()
	a.sayResizers()
	if !sb && !sec && !sp && !wide && !xwide {
		return
	}
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &a.rzOverlayTag)
	pointer.CursorColResize.Add(gtx.Ops)
}
