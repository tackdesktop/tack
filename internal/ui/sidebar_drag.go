package ui

// Dragging in the sidebar (client-boot-render useSidebarDropIndicatorWithGlobals,
// GOFw and the sidebar's drag layer):
//
//   - A conversation is dragged onto a section: the one it is over, when it
//     takes it (core.SectionTakes), has theme-surf-inv-ter behind all its rows
//     (radius 9 at its ends), and every section that doesn't is at opacity .5
//     while the drag lasts. In organize mode a pick takes the others along.
//   - A heading is dragged to another place: a 2px theme-base-pry line above
//     the section it would go before, or under the last one. Which side of a
//     section it is on is by the section's middle.
//   - The target stays the last one it was over, and is the source's own to
//     begin with. Let go of in the list it goes there; anywhere else, or with
//     Escape, nothing happens.
//   - What follows the pointer is the row itself, from where it was: content-sec
//     on base-pry, a heading's at .7 as a whole. For several it is their count,
//     centred on the pointer.
//
// Near the list's ends the list scrolls, as a browser does under a drag.

import (
	"context"
	"image"
	"image/color"
	"time"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/icons"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// sbDrag is a press on a row, and the drag it became.
type sbDrag struct {
	tag               int
	filters, moving   []event.Filter // boxed once: the sidebar allocates nothing per frame
	pressed, dragging bool
	swallow           bool // it ended this frame: the row's click doesn't count
	pressAt, at       f32.Point
	from              image.Rectangle // the row's place when it was pressed
	key               string          // the row's: a section, or a conversation
	heading           bool
	ids               []string        // the conversations dragged
	takes             map[string]bool // the sections that take one of them
	target            string          // the section it was last over
	after             bool            // a heading goes after it
	scrolled          time.Time       // when the list last scrolled under it
}

const (
	sbDragSlop = 4  // px a press moves before it is a drag (Chromium's)
	sbDragEdge = 24 // dp from the list's ends where it scrolls
)

// sbDragEvents follows the pointer. Everything is in the list's frame.
func (a *App) sbDragEvents(gtx layout.Context) {
	s := &a.sidebar
	d := &s.drag
	d.swallow = false
	if d.filters == nil {
		p := pointer.Filter{Target: &d.tag, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel}
		d.filters, d.moving = []event.Filter{p}, []event.Filter{p, key.Filter{Name: key.NameEscape}}
	}
	for {
		fs := d.filters
		if d.dragging {
			fs = d.moving
		}
		ev, ok := gtx.Event(fs...)
		if !ok {
			break
		}
		switch e := ev.(type) {
		case key.Event:
			if e.State == key.Press {
				a.sbDragEnd()
			}
		case pointer.Event:
			a.sbDragEvent(gtx, e)
		}
	}
	if d.dragging {
		a.sbDragScroll(gtx)
		a.sbDragOver(gtx)
	}
}

func (a *App) sbDragEvent(gtx layout.Context, e pointer.Event) {
	s := &a.sidebar
	d := &s.drag
	switch e.Kind {
	case pointer.Press:
		a.sbDragEnd()
		c := a.Core()
		if c == nil || e.Source != pointer.Mouse || e.Buttons != pointer.ButtonPrimary || e.Modifiers != 0 {
			return
		}
		p := s.posAtY(int(e.Position.Y) + s.scrollTop())
		r := s.rowAtPos(p)
		if r == nil || !a.sbDraggable(r) {
			return
		}
		d.pressed, d.pressAt, d.at = true, e.Position, e.Position
		d.key, d.heading = r.key, r.kind == sbHeading
		d.target, d.after = r.section, false
		pad := gtx.Dp(8)
		d.from = image.Rect(pad, 0, gtx.Constraints.Max.X-pad, a.sbRowH(gtx)).Add(image.Pt(0, s.kb.rowOff[p]-s.scrollTop()))
	case pointer.Drag:
		if !d.pressed {
			return
		}
		d.at = e.Position
		if !d.dragging {
			m := d.at.Sub(d.pressAt)
			if n := float32(gtx.Dp(sbDragSlop)); m.X*m.X+m.Y*m.Y <= n*n {
				return
			}
			a.sbDragStart()
		}
		a.Invalidate()
	case pointer.Release:
		if d.dragging {
			d.at = e.Position
			a.sbDragOver(gtx)
			if in := (image.Rectangle{Max: image.Pt(gtx.Constraints.Max.X, s.kb.listH)}); d.at.Round().In(in) {
				a.sbDrop()
			}
			d.swallow = true
		}
		a.sbDragEnd()
	case pointer.Cancel: // a scroll's grab, or the window's focus going
		a.sbDragEnd()
	}
}

// sbDraggable is the rows' canDrag: a conversation which isn't a VIP's, and a
// section whose place is the viewer's to choose, but an empty Starred with its
// banner.
func (a *App) sbDraggable(r *sbRow) bool {
	sec := a.sectionByID(r.section)
	if sec == nil || sec.Type == "priority" {
		return false
	}
	switch r.kind {
	case sbConv:
		cv := a.model().conv(r.key)
		return cv != nil && !cv.File && !cv.Preview
	case sbHeading:
		return a.sidebar.fq == "" && a.Core().SectionMoves(sec.ID) && !sbBannered(sec)
	}
	return false
}

// sbBannered is Starred with "Drag and drop important stuff here" in it.
func sbBannered(sec *sbSection) bool { return sec.StarredBanner && len(sec.Rows) == 0 }

func (a *App) sbDragStart() {
	d := &a.sidebar.drag
	d.dragging, d.scrolled = true, time.Time{}
	d.ids, d.takes = nil, nil
	if d.heading {
		return
	}
	d.ids, d.takes = []string{d.key}, map[string]bool{}
	if e := &a.sidebar.edit; e.on && e.sel[d.key] {
		d.ids = a.sbPicked()
	}
	c, m := a.Core(), a.model()
	for i := range m.Sections {
		sec := &m.Sections[i]
		for _, id := range d.ids {
			d.takes[sec.ID] = d.takes[sec.ID] || c.SectionTakes(sec.ID, sec.Type, id)
		}
	}
}

func (a *App) sbDragEnd() {
	d := &a.sidebar.drag
	if was := d.pressed || d.dragging; was {
		a.Invalidate()
	}
	d.pressed, d.dragging = false, false
}

// sbSectionAt is the section the row at p is of, with its first and last rows;
// none for what is between them.
func (s *sidebarState) sbSectionAt(p int) (id string, first, last int) {
	first, last = p, p
	for r := s.rowAtPos(first); r != nil && r.kind != sbHeading; r = s.rowAtPos(first) {
		if r.kind == sbGap || r.kind == sbDivider || r.kind == sbLink || r.kind == sbNoResults {
			return "", p, p
		}
		first--
	}
	head := s.rowAtPos(first)
	if head == nil {
		return "", p, p
	}
	for r := s.rowAtPos(last + 1); r != nil && r.kind != sbGap && r.kind != sbHeading; r = s.rowAtPos(last + 1) {
		last++
	}
	return head.key, first, last
}

// sbDragOver keeps the target: the section under the pointer.
func (a *App) sbDragOver(gtx layout.Context) {
	s := &a.sidebar
	d := &s.drag
	if !d.at.Round().In(image.Rectangle{Max: image.Pt(gtx.Constraints.Max.X, s.kb.listH)}) {
		return
	}
	y := int(d.at.Y) + s.scrollTop()
	id, first, last := s.sbSectionAt(s.posAtY(y))
	if id == "" {
		return
	}
	if d.heading {
		if sec := a.sectionByID(id); sec == nil || sbBannered(sec) || !a.Core().SectionMoves(id) {
			return
		}
		d.after = y >= (s.kb.rowOff[first]+s.kb.rowOff[last+1])/2
	}
	d.target = id
}

// sbDragScroll scrolls the list while the pointer is near one of its ends, the
// faster the nearer.
func (a *App) sbDragScroll(gtx layout.Context) {
	s := &a.sidebar
	d := &s.drag
	edge, y := float32(gtx.Dp(sbDragEdge)), d.at.Y
	var push float32
	switch {
	case y < edge:
		push = -(edge - y) / edge
	case y > float32(s.kb.listH)-edge:
		push = (y - float32(s.kb.listH) + edge) / edge
	}
	if push == 0 {
		d.scrolled = time.Time{}
		return
	}
	was := s.scrollTop()
	if !d.scrolled.IsZero() {
		dt := min(gtx.Now.Sub(d.scrolled), 50*time.Millisecond)
		if px := int(min(max(push, -1), 1) * float32(gtx.Dp(600)) * float32(dt.Seconds())); px != 0 {
			s.setScrollTop(was + px)
		} else {
			a.Invalidate() // too little time went by to move by a pixel
			return
		}
		if s.scrollTop() == was { // at its end
			return
		}
	}
	d.scrolled = gtx.Now
	a.Invalidate()
}

func (a *App) sbDrop() {
	d := &a.sidebar.drag
	if d.heading {
		id, by, after := d.key, d.target, d.after
		if id != by {
			a.sectionRun(a.sectionFailed, func(ctx context.Context, c *core.App) error { return c.PlaceSection(ctx, id, by, after) }, nil)
		}
		return
	}
	to := a.sectionByID(d.target)
	if to == nil || !d.takes[to.ID] {
		return
	}
	var ids []string
	for _, id := range d.ids {
		if a.sbRowSection(id) != to.ID && a.Core().SectionTakes(to.ID, to.Type, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) > 0 {
		a.moveManyTo(ids, to)
	}
}

// sbDropsIn reports a conversation being dragged that would go into section id.
func (s *sidebarState) sbDropsIn(id string) bool {
	d := &s.drag
	return d.dragging && !d.heading && id != "" && d.target == id && d.takes[id]
}

// layoutSidebarItem is the row at display position p, with what a drag shows on it.
func (a *App) layoutSidebarItem(gtx layout.Context, p int, r *sbRow) layout.Dimensions {
	s := &a.sidebar
	d := &s.drag
	if !d.dragging {
		return a.layoutSidebarRow(gtx, r)
	}
	id, first, last := s.sbSectionAt(p)
	if id == "" {
		return a.layoutSidebarRow(gtx, r)
	}
	m := op.Record(gtx.Ops)
	dims := a.layoutSidebarRow(gtx, r)
	call := m.Stop()
	pad := gtx.Dp(8)
	box := image.Rect(pad, 0, dims.Size.X-pad, dims.Size.Y)
	half := func() paint.OpacityStack { // .5 as the browser mixes it over the sidebar
		return paint.PushOpacity(gtx.Ops, float32(theme.LinearAlpha(theme.WithAlpha(a.sbPal.SidebarText, 0x80), a.sbBase).A)/255)
	}
	switch {
	case d.heading:
		call.Add(gtx.Ops)
		line := gtx.Dp(2)
		switch {
		case p == first && (d.target == id && !d.after || d.after && d.target == s.sbSectionBefore(first)):
			theme.Fill(gtx, image.Rect(box.Min.X, 0, box.Max.X, line), a.sbDropLine())
		case p == last && d.after && d.target == id && s.sbSectionAfter(last) == "":
			theme.Fill(gtx, image.Rect(box.Min.X, box.Max.Y-line, box.Max.X, box.Max.Y), a.sbDropLine())
		}
	case !d.takes[id]:
		o := half()
		call.Add(gtx.Ops)
		o.Pop()
	default:
		if d.target == id {
			rad := gtx.Dp(9)
			rr := clip.RRect{Rect: box}
			if p == first {
				rr.NW, rr.NE = rad, rad
			}
			if p == last {
				rr.SW, rr.SE = rad, rad
			}
			st := rr.Push(gtx.Ops)
			paint.Fill(gtx.Ops, a.sbPal.SidebarHover)
			st.Pop()
		}
		if r.kind != sbConv || r.key != d.key {
			call.Add(gtx.Ops)
			break
		}
		o := half()
		theme.RRect(gtx, box, gtx.Dp(6), theme.Over(theme.WithAlpha(a.th.C.SidebarButton, 0x38), a.sbBase)) // surf-inv-pry, as the simplified layout's boxes
		call.Add(gtx.Ops)
		o.Pop()
	}
	return dims
}

// sbSectionBefore is the section over the one whose heading is at p, and
// sbSectionAfter the one under the one whose last row is at p ("" for none).
func (s *sidebarState) sbSectionBefore(p int) string {
	for p--; p >= 0; p-- {
		if id, _, _ := s.sbSectionAt(p); id != "" {
			return id
		}
	}
	return ""
}

func (s *sidebarState) sbSectionAfter(p int) string {
	for p++; p < len(s.kb.order); p++ {
		if id, _, _ := s.sbSectionAt(p); id != "" {
			return id
		}
	}
	return ""
}

// layoutSbDrag is over the list: it hears the pointer, passing it on, and draws
// what follows it over everything.
func (a *App) layoutSbDrag(gtx layout.Context) {
	d := &a.sidebar.drag
	func() {
		defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, &d.tag)
		if d.dragging {
			pointer.CursorDefault.Add(gtx.Ops)
		}
	}()
	if !d.dragging {
		return
	}
	m := op.Record(gtx.Ops)
	a.layoutSbDragged(gtx)
	op.Defer(gtx.Ops, m.Stop())
}

func (a *App) layoutSbDragged(gtx layout.Context) {
	s := &a.sidebar
	d := &s.drag
	c := &a.th.C
	defer op.Offset(d.from.Min.Add(d.at.Sub(d.pressAt).Round())).Push(gtx.Ops).Pop()
	size := d.from.Size()
	if len(d.ids) > 1 {
		txt := i18n.NS("channel_sidebar").T("{count, plural, =1 {# selected} other {# selected}}", "count", len(d.ids))
		pad := gtx.Dp(16)
		w := a.th.Measure(gtx, 15, theme.Regular, txt) + 2*pad
		defer op.Offset(image.Pt(int(d.pressAt.X)-d.from.Min.X-w/2, 0)).Push(gtx.Ops).Pop()
		theme.RRect(gtx, image.Rect(0, 0, w, size.Y), gtx.Dp(6), a.sbPal.SidebarActive)
		at(gtx, image.Pt(pad, 0), image.Pt(w, size.Y), func(gtx layout.Context) layout.Dimensions {
			return vcenter(gtx, size.Y, func(gtx layout.Context) layout.Dimensions {
				return a.th.Label(gtx, 15, theme.Regular, a.sbPal.SidebarActiveText, txt)
			})
		})
		return
	}
	rad, one := gtx.Dp(4), max(1, gtx.Dp(1))
	x := gtx.Dp(8)
	if d.heading { // on nothing of its own: where it would go shows through
		sec := a.sectionByID(d.key)
		if sec == nil {
			return
		}
		defer paint.PushOpacity(gtx.Ops, float32(theme.LinearAlpha(theme.WithAlpha(c.Bg, 0xaa), a.sbBase).A)/255).Pop()
		rad = gtx.Dp(6)
		theme.RRect(gtx, image.Rectangle{Max: size}, rad, c.Bg)
		defer clip.UniformRRect(image.Rectangle{Max: size}, rad).Push(gtx.Ops).Pop()
		r := sbRow{kind: sbHeading, key: sec.ID, label: sectionLabel(sec), icon: sectionIcon(sec.Type), emoji: sec.EmojiURL}
		a.sbIconAndName(gtx, &r, x, size, c.FgMuted)
		return
	}
	theme.RRect(gtx, image.Rectangle{Max: size}.Inset(-one), rad+one, theme.Over(theme.WithAlpha(c.Fg, 0x0d), c.Bg))
	theme.RRect(gtx, image.Rectangle{Max: size}, rad, c.Bg)
	defer clip.UniformRRect(image.Rectangle{Max: size}, rad).Push(gtx.Ops).Pop()
	fg := theme.Over(theme.WithAlpha(c.FgMuted, 0xb3), c.Bg)
	cv := a.model().conv(d.key)
	if cv == nil {
		return
	}
	still := *cv // no tooltips under the pointer
	still.Shared, still.Code, still.Unread = false, nil, false
	x += gtx.Dp(16)
	at(gtx, image.Pt(x, 0), image.Pt(sbUnbounded, size.Y), func(gtx layout.Context) layout.Dimensions {
		return sbEntity{a: a, conv: &still, label: cv.displayName(), fg: fg, weight: theme.Regular, rowH: size.Y, width: sbUnbounded}.layout(gtx, nil)
	})
}

// sbIconAndName is a heading's icon and name as its row has them, from x.
func (a *App) sbIconAndName(gtx layout.Context, r *sbRow, x int, size image.Point, fg color.NRGBA) {
	is := gtx.Dp(16)
	at(gtx, image.Pt(x, (size.Y-is+1)/2), image.Pt(is, is), func(gtx layout.Context) layout.Dimensions {
		if r.emoji != "" {
			if img, ok := a.images.Get(r.emoji, is); ok {
				return theme.Image(gtx, img, image.Pt(is, is), 0)
			}
			return layout.Dimensions{Size: image.Pt(is, is)}
		}
		return icons.Get(r.icon)(gtx, 16, fg)
	})
	x += gtx.Dp(24)
	at(gtx, image.Pt(x, gtx.Dp(1)), image.Pt(max(0, size.X-x), size.Y), func(gtx layout.Context) layout.Dimensions {
		return vcenter(gtx, size.Y, func(gtx layout.Context) layout.Dimensions {
			return a.th.Label(gtx, 15, theme.Regular, fg, r.label)
		})
	})
}

// sbDropLine is theme-base-pry in the sidebar: light on a dark one.
func (a *App) sbDropLine() color.NRGBA {
	if a.th.Dark || a.sbInverted() {
		return a.th.C.ChromeBasePry
	}
	return a.th.C.SidebarTextUnread
}
