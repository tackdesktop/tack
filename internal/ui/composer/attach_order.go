package composer

import (
	"image"
	"math"
	"slices"
	"time"

	"gioui.org/f32"
	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/some-du6e/clack/internal/ui/aloud"
	"github.com/some-du6e/clack/internal/ui/icons"
	"github.com/some-du6e/clack/internal/ui/shortcut"
)

// A draft's files as BaseComposerAttachments has them: the videos before the others, a line
// between them, and each file dragged to another's place, which is the order it is sent in
// (reorderDraftFileIds). And its tiles by keyboard: each is a button, and so is the x over
// it, which the focus shows too; Delete takes out what has the focus, which goes to the x of
// another file, or to the field.

// attDrag is a file on its way to another's place. UI goroutine.
type attDrag struct {
	in        input.Source // the window it is dragged in: another may show the same draft
	c         *attChip
	id        pointer.ID
	from, at  f32.Point // where its tile is held, and where the pointer is in the gallery
	on        bool      // it moved: it isn't a click
	over      *attChip  // whose place it would take, nil for none
	fromRight bool      // it goes before over, and not after it
}

// attTile is a file where the gallery has it.
type attTile struct {
	v attView
	r image.Rectangle
}

const (
	attDragSlop  = 4 // dp
	attDragShift = 6 // dp: .p-draft_image_file__btn--hovered-left and -right
	attDragTime  = 125 * time.Millisecond
)

// video reports that Slack would have v among the videos, before the other files.
func (v *attView) video() bool { return v.draftVideo || v.pendingVideo }

// videosFirst has the videos before the others, and says how many they are.
func videosFirst(vs []attView) (n int) {
	slices.SortStableFunc(vs, func(a, b attView) int {
		switch {
		case a.video() == b.video():
			return 0
		case a.video():
			return -1
		}
		return 1
	})
	for n < len(vs) && vs[n].video() {
		n++
	}
	return n
}

// separator is .p-composer_attachments__separator in the gallery after x: a line as tall as
// a tile, with the gallery's room on both sides. Where there is none for it, a new row.
func (a *attachments) separator(gtx layout.Context, x, y, px, gap, pad, avail int) (int, int) {
	w := max(1, gtx.Dp(1))
	if x+w > avail {
		return 0, y + px + gap
	}
	fillRect(gtx, image.Rect(pad+x, pad+y, pad+x+w, pad+y+px), a.h.Theme().C.Border)
	return x + w + gap, y
}

// canDrag is PendingFile's canDrag: once it is uploaded. What plays in a tile has the
// pointer for itself, but at its edge.
func (t *attTile) canDrag(gtx layout.Context, at f32.Point) bool {
	if t.v.preparing || t.v.failed || t.v.gone {
		return false
	}
	if t.v.c.clip != nil && !t.v.pendingVideo || t.v.audio {
		return !at.Round().In(image.Rectangle{Max: t.r.Size()}.Inset(gtx.Dp(12)))
	}
	return true
}

// dragged is the drag in gtx's window, an empty one where there is none.
func (a *attachments) dragged(gtx layout.Context) *attDrag {
	if a.drag.in != gtx.Source {
		return &attDrag{}
	}
	return &a.drag
}

// escapeDrag ends a drag where it began, on Escape, before the field hears of the key.
func (a *attachments) escapeDrag(gtx layout.Context) {
	for a.dragged(gtx).on {
		e, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			shortcut.HoldEscape()
			return
		}
		if k, ok := e.(key.Event); ok && k.State == key.Press {
			a.drag = attDrag{}
			a.h.Invalidate()
		}
	}
}

// updateDrag follows the file that is dragged among ts, of which the first videos are videos.
func (a *attachments) updateDrag(gtx layout.Context, ts []attTile) {
	for i := range ts {
		t := &ts[i]
		c := t.v.c
		for {
			ev, ok := gtx.Event(pointer.Filter{Target: &c.held, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
			if !ok {
				break
			}
			e, ok := ev.(pointer.Event)
			if !ok {
				continue
			}
			d := &a.drag
			if e.Kind != pointer.Press && d.in != gtx.Source {
				continue
			}
			switch e.Kind {
			case pointer.Press:
				if e.Buttons == pointer.ButtonPrimary && t.canDrag(gtx, e.Position) {
					*d = attDrag{in: gtx.Source, c: c, id: e.PointerID, from: e.Position}
				}
			case pointer.Drag:
				if d.c != c || d.id != e.PointerID {
					continue
				}
				if by := e.Position.Sub(d.from); !d.on {
					if math.Hypot(float64(by.X), float64(by.Y)) < float64(gtx.Dp(attDragSlop)) {
						continue
					}
					d.on = true
					gtx.Execute(pointer.GrabCmd{Tag: &c.held, ID: e.PointerID})
				}
				d.at = layout.FPt(t.r.Min).Add(e.Position)
				a.dragOver(ts, i)
				a.h.Invalidate()
			case pointer.Release, pointer.Cancel:
				if d.c != c {
					continue
				}
				if d.on && d.over != nil && e.Kind == pointer.Release {
					a.reorder(c, d.over)
				}
				*d = attDrag{}
				a.h.Invalidate()
			}
		}
	}
	if d := a.dragged(gtx); d.c != nil && !slices.ContainsFunc(ts, func(t attTile) bool { return t.v.c == d.c }) {
		*d = attDrag{} // it is gone
	}
}

// dragOver finds whose place the i-th of ts, which is dragged, would take: one of the
// videos', or of the others', as it is.
func (a *attachments) dragOver(ts []attTile, i int) {
	a.drag.over = nil
	for j := range ts {
		if j != i && a.drag.at.Round().In(ts[j].r) && ts[j].v.video() == ts[i].v.video() {
			a.drag.over, a.drag.fromRight = ts[j].v.c, i > j
			return
		}
	}
}

// reorder has c take to's place (reorderDraftFileIds).
func (a *attachments) reorder(c, to *attChip) {
	a.mu.Lock()
	i, j := slices.Index(a.chips, c), slices.Index(a.chips, to)
	if i < 0 || j < 0 || i == j {
		a.mu.Unlock()
		return
	}
	a.chips = slices.Insert(slices.Delete(slices.Clone(a.chips), i, i+1), j, c)
	a.mu.Unlock()
	a.h.Invalidate()
	a.notify() // the draft has its files in this order
}

// shift is how far the i-th of ts is from its place, for the one that is dragged to go in
// beside it: the one under the pointer and the one on its other side each make room.
func (a *attachments) shift(gtx layout.Context, ts []attTile, i int) int {
	want, d, c := float32(0), a.dragged(gtx), ts[i].v.c
	if a.drag.on && !d.on { // in another window
		return 0
	}
	if d.over != nil {
		beside := func(j int) bool {
			return j >= 0 && j < len(ts) && ts[j].v.c == d.over && ts[j].v.video() == ts[i].v.video()
		}
		switch {
		case c == d.over && d.fromRight, !d.fromRight && beside(i-1):
			want = 1
		case c == d.over, d.fromRight && beside(i+1):
			want = -1
		}
	}
	if c.shift != want {
		step := float32(1)
		if !c.shifted.IsZero() {
			step = float32(gtx.Now.Sub(c.shifted)) / float32(attDragTime)
		} else {
			step = 0
		}
		c.shifted = gtx.Now
		if c.shift < want {
			c.shift = min(c.shift+step, want)
		} else {
			c.shift = max(c.shift-step, want)
		}
		gtx.Execute(op.InvalidateCmd{})
	}
	if c.shift == want {
		c.shifted = time.Time{}
	}
	return int(math.Round(float64(c.shift) * float64(gtx.Dp(attDragShift))))
}

// dropLine is .p-draft_image_file__dropping_divider, in the room r's tile has made.
func (a *attachments) dropLine(gtx layout.Context, r image.Rectangle, first bool) {
	w, out := gtx.Dp(2), gtx.Dp(7)
	x := r.Max.X + out - w
	if a.drag.fromRight {
		if x = r.Min.X - out; first {
			x = r.Min.X - gtx.Dp(2)
		}
	}
	fillRect(gtx, image.Rect(x, r.Min.Y, x+w, r.Max.Y), a.h.Theme().C.Link)
}

// ghost is the file that is dragged, over everything else, where the pointer holds it.
func (a *attachments) ghost(gtx layout.Context, t attTile) {
	m := op.Record(gtx.Ops)
	at := a.drag.at.Sub(a.drag.from).Round()
	off := op.Offset(at).Push(gtx.Ops)
	see := paint.PushOpacity(gtx.Ops, .7)
	th, r, rad := a.h.Theme(), image.Rectangle{Max: t.r.Size()}, gtx.Dp(attRadius)
	switch v := t.v; {
	case v.asImage:
		a.drawThumb(gtx, th, v, r, rad)
	case v.pendingVideo:
		a.drawPendingVideo(gtx, th, v, r, rad)
	case v.draftVideo:
		a.drawDraftVideo(gtx, th, v, r, rad)
	default:
		a.drawCard(gtx, th, v, r, rad)
	}
	see.Pop()
	off.Pop()
	op.Defer(gtx.Ops, m.Stop())
}

// tileButton is what is attached, as a button. A click leaves the focus where it is: in the
// field, with what is being written.
type tileButton struct {
	click gesture.Click
	round unit.Dp // its corners
}

// RingRadius is how round the ring is that the window draws where the focus is.
func (b *tileButton) RingRadius() unit.Dp { return b.round }

// clicked reports a click of it, or Enter or Space on it.
func (b *tileButton) clicked(gtx layout.Context) bool {
	yes := false
	for {
		e, ok := b.click.Update(gtx.Source)
		if !ok {
			break
		}
		yes = yes || e.Kind == gesture.KindClick
	}
	for {
		e, ok := gtx.Event(key.FocusFilter{Target: b}, key.Filter{Focus: b, Name: key.NameReturn},
			key.Filter{Focus: b, Name: key.NameEnter}, key.Filter{Focus: b, Name: key.NameSpace})
		if !ok {
			break
		}
		if k, ok := e.(key.Event); ok && k.State == key.Press {
			yes = true
		}
	}
	return yes
}

// add has r take its clicks and its focus. says is what it is, for a screen reader.
func (b *tileButton) add(gtx layout.Context, r image.Rectangle, round unit.Dp, says string) {
	b.round = round
	defer clip.Rect(r).Push(gtx.Ops).Pop()
	semantic.Button.Add(gtx.Ops)
	b.click.Add(gtx.Ops)
	event.Op(gtx.Ops, b)
	pointer.CursorPointer.Add(gtx.Ops)
	aloud.Part(gtx.Ops, r.Max, says)
}

func (b *tileButton) focused(gtx layout.Context) bool { return gtx.Focused(b) }

// deleted reports Delete or Backspace with the focus on one of tags.
func deleted(gtx layout.Context, tags ...event.Tag) bool {
	yes := false
	for _, t := range tags {
		for {
			e, ok := gtx.Event(key.Filter{Focus: t, Name: key.NameDeleteForward}, key.Filter{Focus: t, Name: key.NameDeleteBackward})
			if !ok {
				break
			}
			if k, ok := e.(key.Event); ok && k.State == key.Press {
				yes = true
			}
		}
	}
	return yes
}

// removed reports that the tile of open (nil: it does nothing) and remove is to go, and
// whether by keyboard.
func removed(gtx layout.Context, open *tileButton, remove *widget.Clickable) (yes, byKey bool) {
	if remove.Clicked(gtx) {
		return true, !remove.Hovered()
	}
	tags := []event.Tag{remove}
	if open != nil {
		tags = append(tags, open)
	}
	del := deleted(gtx, tags...)
	return del, del
}

// focusAfter gives the focus somewhere once a tile was taken out by keyboard: to the x of
// the first file there is, else to the field.
func (a *attachments) focusAfter(gtx layout.Context, gone *attChip) {
	a.mu.Lock()
	var next *attChip
	if gone != nil {
		for _, c := range a.chips {
			if c != gone {
				next = c
				break
			}
		}
	}
	a.mu.Unlock()
	if next != nil {
		gtx.Execute(key.FocusCmd{Tag: &next.remove})
	} else if a.toField != nil {
		a.toField()
	}
}

// removeTile is RemoveUnfurlButton over the corner of a tile w wide: a base-inv-pry circle
// with close-filled in content-inv-pry. It is there for Tab when it doesn't show.
func (a *attachments) removeTile(gtx layout.Context, b *widget.Clickable, w int, shown bool, says string) {
	th := a.h.Theme()
	over, d, ic := gtx.Dp(10), gtx.Dp(20), gtx.Dp(12)
	offset(gtx, w-d+over, -over, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(image.Pt(d, d))
		return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			sz := image.Pt(d, d)
			if shown {
				fillCircle(gtx, image.Pt(d/2, d/2), d/2, th.C.Tooltip)
				offset(gtx, (d-ic)/2, (d-ic)/2, func(gtx layout.Context) layout.Dimensions {
					return icons.Get("close-filled")(gtx, unit.Dp(12), th.C.TooltipText)
				})
			}
			pointer.CursorPointer.Add(gtx.Ops)
			aloud.Hint(gtx.Ops, sz, says)
			return layout.Dimensions{Size: sz}
		})
	})
}
