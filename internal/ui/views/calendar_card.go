package views

import (
	"cmp"
	"image"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"

	"github.com/some-du6e/clack/internal/agenda"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/popups"
)

// calCard is an event opened: who goes, the call, and the viewer's answer.
type calCard struct {
	v    *Calendar
	e    agenda.Event
	more atomic.Pointer[agenda.Details] // nil until the guests are known
	pop  *popups.Popover

	join, move, cancel, out widget.Clickable
	answers                 [3]widget.Clickable
	list                    widget.List
}

const calCardW = 340

var calAnswers = [3]struct{ id, name string }{{"accepted", "Yes"}, {"tentative", "Maybe"}, {"declined", "No"}}

func (v *Calendar) details(e agenda.Event) {
	ph, ok := v.h.(popups.Host)
	if !ok {
		return
	}
	c := &calCard{v: v, e: e}
	at := image.Point{}
	if pp, ok := v.h.(interface{ PointerPos() image.Point }); ok {
		at = pp.PointerPos()
	}
	c.pop = popups.NewPopover(ph, c.layout, popups.PopoverOpts{Anchor: image.Rectangle{Min: at, Max: at.Add(image.Pt(1, 1))}, Side: popups.Right, Width: calCardW, Gap: 12})
	ph.ShowOverlay(c.pop)
	go func() {
		if d, ok := v.src.Details(e.ID); ok {
			c.more.Store(&d)
			v.h.Invalidate()
		}
	}()
}

// when is the event's day and hours.
func (c *calCard) when() string {
	loc, e := i18n.Locale(), c.e
	day := func(t time.Time) string {
		return upperFirst(i18n.Weekday(loc, t, false)) + ", " + i18n.CalendarDate(loc, t, i18n.CalendarOpts{ExcludeYear: true})
	}
	last := e.End
	if e.AllDay {
		if last = last.AddDate(0, 0, -1); !last.After(e.Start) {
			return day(e.Start) + ", " + nsAgenda.T("all day")
		}
		return day(e.Start) + " – " + day(last)
	}
	if sameDay(e.Start, last) {
		return day(e.Start) + ", " + clock(e.Start) + " – " + clock(last)
	}
	return day(e.Start) + ", " + clock(e.Start) + " – " + day(last) + ", " + clock(last)
}

func (c *calCard) actions(gtx C) {
	v, e := c.v, &c.e
	form := func(open func(token, id string)) {
		if svc := v.h.Core(); svc != nil {
			token := svc.Interactive().ClientToken()
			c.pop.Dismiss()
			go open(token, e.ID)
		}
	}
	for c.move.Clicked(gtx) {
		form(func(token, id string) { v.src.Move(token, id, time.Time{}, 0) })
	}
	for c.cancel.Clicked(gtx) {
		form(v.src.Cancel)
	}
	for c.join.Clicked(gtx) {
		c.pop.Dismiss()
		hostHandler{v.h}.follow(e.Join, false)
	}
	for c.out.Clicked(gtx) {
		c.pop.Dismiss()
		hostHandler{v.h}.follow(e.Link, false)
	}
	for i := range c.answers {
		for c.answers[i].Clicked(gtx) {
			id, was := calAnswers[i].id, e.Answer
			if id == was {
				continue
			}
			e.Answer = id
			go func() {
				if err := v.src.Answer(e.ID, id); err != nil {
					v.h.Toast(nsAgenda.T("Your answer wasn’t sent. Try again."))
					c.pop.Dismiss()
				}
			}()
		}
	}
}

func (c *calCard) layout(gtx C) D {
	v, e := c.v, c.e
	c.actions(gtx)
	e = c.e
	line := func(icon string, w W) layout.FlexChild {
		return layout.Rigid(inset(6, 0, 0, 0, func(gtx C) D {
			return row(gtx, layout.Start, layout.Rigid(func(gtx C) D { return v.icon(gtx, icon, 18, v.p.Sec) }), hgap(10), layout.Flexed(1, w))
		}))
	}
	text := func(s string, lines int) W {
		return func(gtx C) D { return v.para(gtx, 14, 20, wReg, v.p.Text, lines, s) }
	}
	title := cmp.Or(e.Title, nsAgenda.T("(no title)"))
	ch := []layout.FlexChild{layout.Rigid(func(gtx C) D { return v.para(gtx, 18, 24, wBlack, v.p.Text, 4, title) })}
	if e.Cancelled {
		ch = append(ch, layout.Rigid(func(gtx C) D { return v.label(gtx, 13, wBold, v.p.Red, nsAgenda.T("This meeting was cancelled")) }))
	}
	ch = append(ch, line("clock", text(c.when(), 3)))
	if e.Place != "" {
		ch = append(ch, line("map", text(e.Place, 2)))
	}
	if e.Text != "" {
		ch = append(ch, line("info", text(e.Text, 4)))
	}
	if d := c.more.Load(); d != nil {
		if !e.Mine {
			ch = append(ch, line("user", text(nsAgenda.T("Organized by {name}", "name", v.person(d.Organizer)), 2)))
		}
		if len(d.Guests) > 0 {
			ch = append(ch, line("user-groups", func(gtx C) D { return c.guests(gtx, d.Guests) }))
		}
	} else if e.Invited > 0 {
		ch = append(ch, line("user-groups", text(nsAgenda.T("{count, plural, =1{# guest} other {# guests}}", "count", e.Invited), 1)))
	}
	if e.Join != "" && !e.Cancelled {
		ch = append(ch, vgap(14), layout.Rigid(func(gtx C) D { return v.button(gtx, &c.join, btnPrimary, false, nsAgenda.T("Join")) }))
	}
	writes := v.src.Writes()
	if writes && !e.Mine && !e.Cancelled && e.End.After(v.now()) {
		ch = append(ch, vgap(14), layout.Rigid(func(gtx C) D { return v.label(gtx, 13, wBold, v.p.Sec, nsAgenda.T("Are you going?")) }), vgap(6), layout.Rigid(c.rsvp))
	}
	var foot []layout.FlexChild
	add := func(b *widget.Clickable, kind btnKind, s string) {
		if len(foot) > 0 {
			foot = append(foot, hgap(8))
		}
		foot = append(foot, layout.Rigid(func(gtx C) D { return v.button(gtx, b, kind, true, s) }))
	}
	if writes && e.Mine && !e.Cancelled && !e.AllDay && e.End.After(v.now()) {
		add(&c.move, btnOutline, nsAgenda.T("Change time"))
		add(&c.cancel, btnOutline, nsAgenda.T("Cancel meeting"))
	}
	if e.Link != "" {
		add(&c.out, btnGhost, nsAgenda.T("Open in Outlook"))
	}
	if len(foot) > 0 {
		ch = append(ch, vgap(14), layout.Rigid(func(gtx C) D { return row(gtx, layout.Middle, foot...) }))
	}
	return inset(16, 16, 16, 16, func(gtx C) D {
		d := col(gtx, ch...)
		d.Size.X = gtx.Constraints.Max.X
		return d
	})(gtx)
}

func (c *calCard) rsvp(gtx C) D {
	var ch []layout.FlexChild
	for i, a := range calAnswers {
		if i > 0 {
			ch = append(ch, hgap(8))
		}
		kind := btnOutline
		if c.e.Answer == a.id {
			kind = btnPrimary
		}
		ch = append(ch, layout.Rigid(func(gtx C) D { return c.v.button(gtx, &c.answers[i], kind, true, nsAgenda.T(a.name)) }))
	}
	return row(gtx, layout.Middle, ch...)
}

func (b *base) person(id string) string {
	if c := b.h.Core(); c != nil {
		if u, ok := c.User(id); ok {
			return u.Name
		}
	}
	return ""
}

// guests are the invited, those who go first, and what each answered.
func (c *calCard) guests(gtx C, gs []agenda.Guest) D {
	v := c.v
	names := map[string]string{"accepted": nsAgenda.T("going"), "tentative": nsAgenda.T("maybe"), "declined": nsAgenda.T("not going"), "": nsAgenda.T("no answer")}
	each := map[string]string{"accepted": nsAgenda.T("is going"), "tentative": names["tentative"], "declined": nsAgenda.T("isn’t going"), "": names[""]}
	order := []string{"accepted", "tentative", "", "declined"}
	var sorted []agenda.Guest
	count := map[string]int{}
	for _, o := range order {
		for _, g := range gs {
			if g.Answer == o {
				sorted = append(sorted, g)
				count[o]++
			}
		}
	}
	var sum []string
	for _, o := range order {
		if count[o] > 0 {
			sum = append(sum, strconv.Itoa(count[o])+" "+names[o])
		}
	}
	h := gtx.Dp(26)
	return col(gtx,
		layout.Rigid(func(gtx C) D {
			return v.para(gtx, 14, 20, wReg, v.p.Text, 2, nsAgenda.T("{count, plural, =1{# guest} other {# guests}}", "count", len(gs))+": "+strings.Join(sum, ", "))
		}),
		vgap(4),
		layout.Rigid(func(gtx C) D {
			gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, h*6+h/2)
			return v.scrollList(gtx, &c.list, len(sorted), func(gtx C, i int) D {
				g := sorted[i]
				gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, h))
				url, name := "", v.person(g.User)
				if svc := v.h.Core(); svc != nil {
					if u, ok := svc.User(g.User); ok {
						url = u.Avatar
					}
				}
				return row(gtx, layout.Middle,
					layout.Rigid(func(gtx C) D { return v.avatar(gtx, url, 20) }), hgap(8),
					layout.Flexed(1, func(gtx C) D { gtx.Constraints.Min.X = 0; return v.label(gtx, 13, wReg, v.p.Text, name) }), hgap(8),
					layout.Rigid(func(gtx C) D { return v.label(gtx, 12, wReg, v.p.Muted, each[g.Answer]) }), hgap(14))
			})
		}))
}
