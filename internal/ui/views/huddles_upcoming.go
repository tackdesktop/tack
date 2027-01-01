package views

import (
	"cmp"
	"image"
	"slices"
	"strconv"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"github.com/some-du6e/clack/internal/agenda"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/popups"
)

// UpcomingHuddlesSection of the Huddles page (Slack's huddles-page chunk,
// 2026-12-31): the calendar's next calls, at most three of the seven days from
// today on, each in a history row. Slack takes them from the calendar app and
// draws them under external_huddles; here they are the service's calendar's.

const (
	upShown  = 3
	upDays   = 7
	upSoon   = 10 * time.Minute // isUpcomingHuddleStartingSoon
	upJoin   = time.Minute      // from here on the button joins
	upReread = 30 * time.Second
)

// hdUpcoming is the section's state.
type hdUpcoming struct {
	src    agenda.Source
	events []agenda.Event // the calls of the days read
	known  bool
	err    error
	day    time.Time
	asked  time.Time
	guests map[string][]string // who is invited, by guestKey (under mu)
}

// Upcoming gives the page a calendar: its next calls are a section. Before the
// first frame.
func (v *Huddles) Upcoming(src agenda.Source) { v.up.src = src }

// CalendarChanged has the next calls read again. Any goroutine.
func (v *Huddles) CalendarChanged() {
	v.upStale.Store(true)
	v.h.Invalidate()
}

// loadUpcoming brings the calls up to date.
func (v *Huddles) loadUpcoming(now time.Time) {
	u := &v.up
	day := agenda.Day(now)
	if day.Equal(u.day) && !v.upStale.Load() && now.Sub(u.asked).Abs() < upReread {
		return
	}
	v.upStale.Store(false)
	u.day, u.asked = day, now
	var all []agenda.Event
	all, u.known, u.err = u.src.Between(day, day.AddDate(0, 0, upDays))
	u.events = slices.DeleteFunc(all, func(e agenda.Event) bool {
		return e.Join == "" || e.AllDay || e.Cancelled || e.Answer == "declined"
	})
	slices.SortStableFunc(u.events, func(a, b agenda.Event) int { return cmp.Compare(a.Start.Unix(), b.Start.Unix()) })
}

// upcoming is what the section shows at now: the next calls, and whether there
// are more of them.
func (v *Huddles) upcoming(now time.Time) (out []agenda.Event, more bool) {
	for _, e := range v.up.events {
		if !e.End.After(now) {
			continue
		}
		if len(out) == upShown {
			return out, true
		}
		out = append(out, e)
	}
	return out, false
}

// upWake is when what the section says of events changes next.
func upWake(events []agenda.Event, now time.Time) time.Duration {
	wake := time.Hour
	for _, e := range events {
		left := e.Start.Sub(now)
		switch {
		case left > upSoon:
			left -= upSoon
		case left > upJoin:
			left = (left-1)%time.Minute + 1 // the next minute of the count
		default:
			left = e.End.Sub(now)
		}
		wake = min(wake, left)
	}
	return max(wake, time.Second)
}

// guestKey names who is invited to e: somebody more, and it is asked again.
func guestKey(e agenda.Event) string { return e.ID + "/" + strconv.Itoa(e.Invited) }

// invited is who is invited to e, asked for the first time it is seen.
func (v *Huddles) invited(e agenda.Event) []string {
	k := guestKey(e)
	v.mu.Lock()
	defer v.mu.Unlock()
	ids, asked := v.up.guests[k]
	if asked || e.Invited == 0 {
		return ids
	}
	if v.up.guests == nil || len(v.up.guests) > 64 {
		v.up.guests = map[string][]string{}
	}
	v.up.guests[k] = nil
	go func() {
		d, ok := v.up.src.Details(e.ID)
		if !ok {
			return
		}
		var ids []string
		for _, id := range append([]string{d.Organizer}, guestIDs(d.Guests)...) {
			if id != "" && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
		v.mu.Lock()
		v.up.guests[k] = ids
		v.mu.Unlock()
		v.h.Invalidate()
	}()
	return nil
}

func guestIDs(gs []agenda.Guest) []string {
	out := make([]string, len(gs))
	for i, g := range gs {
		out[i] = g.User
	}
	return out
}

// layoutUpcoming is the section: "Upcoming", the calls and, past three of
// them, the way to the calendar; with none, that there is none and how to
// make one.
func (v *Huddles) layoutUpcoming(gtx C) D {
	now := CalendarNow()
	v.loadUpcoming(now)
	events, more := v.upcoming(now)
	if len(events) == 0 && (!v.up.known || v.up.err != nil || !v.up.src.Writes()) {
		return D{}
	}
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(upWake(events, now))})
	w := gtx.Constraints.Max.X
	x, cw := hdColumn(gtx, w)
	defer opOffset(gtx, image.Pt(x, 0)).Pop()
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(cw, 1<<20)}
	kids := []layout.FlexChild{
		layout.Rigid(func(gtx C) D {
			return v.para(gtx, 15, 22, wBold, v.tok("dt_color-content-pry"), 1, nsHuddles.T("Upcoming"))
		}),
		vgap(20),
	}
	for i, e := range events {
		kids = append(kids, layout.Rigid(func(gtx C) D {
			gtx.Constraints = layout.Constraints{Min: image.Pt(cw, 0), Max: image.Pt(cw, 1<<20)}
			return v.upcomingRow(gtx, e, now, i == 0, i == len(events)-1)
		}))
	}
	switch {
	case len(events) == 0:
		kids = append(kids, layout.Rigid(func(gtx C) D { return v.noneUpcoming(gtx, now) }), vgap(32))
	case more: // SeeAllEventsButton
		all := v.clk("up:all")
		for all.Clicked(gtx) {
			v.h.Navigate("calendar")
		}
		kids = append(kids, vgap(12), layout.Rigid(func(gtx C) D {
			return v.linkText(gtx, all, 13, nsHuddles.T("See all events in your calendar"))
		}), vgap(32))
	default:
		kids = append(kids, vgap(32))
	}
	d := col(g, kids...)
	return D{Size: image.Pt(w, d.Size.Y)}
}

// noneUpcoming is UpcomingHuddlesPlaceholder: a dashed box that offers to make
// a meeting.
func (v *Huddles) noneUpcoming(gtx C, now time.Time) D {
	c := v.clk("up:new")
	for c.Clicked(gtx) {
		if app := v.h.Core(); app != nil {
			token := app.Interactive().ClientToken()
			go v.up.src.New(token, nextHalf(now), 30*time.Minute)
		}
	}
	B, pad := gtx.Constraints.Max.X, gtx.Dp(24)
	in := recordTo(gtx, func(gtx C) D {
		gtx.Constraints = layout.Constraints{Min: image.Pt(B-2*pad, 0), Max: image.Pt(B-2*pad, 1<<20)}
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min.X = 0
				return v.label(gtx, 13, wReg, v.tok("dt_color-content-ter"), nsHuddles.T("Nothing scheduled yet. Want to meet with people at a later time?"))
			}),
			vgap(4),
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min.X = 0
				return v.linkText(gtx, c, 13, nsAgenda.T("New meeting"))
			}),
		)
	})
	size := image.Pt(B, in.d.Size.Y+2*pad)
	v.dashedBorder(gtx, image.Rectangle{Max: size}, gtx.Dp(8), v.tokOver("dt_color-otl-sec", v.tok("dt_color-base-sec")))
	defer opOffset(gtx, image.Pt(pad, pad)).Pop()
	in.call.Add(gtx.Ops)
	return D{Size: size}
}

// upcomingRow is UpcomingHuddleItem.
func (v *Huddles) upcomingRow(gtx C, e agenda.Event, now time.Time, first, last bool) D {
	B := gtx.Constraints.Max.X
	key := "up:" + e.ID
	joinC, faceC, moreC := v.clk(key+":join"), v.clk(key+":faces"), v.clk(key+":more")
	title := cmp.Or(e.Title, nsHuddles.T("Scheduled huddle"))
	people := v.invited(e)
	left := e.Start.Sub(now)
	soon := left <= upSoon
	join := func() { hostHandler{v.h}.follow(e.Join, false) }
	who := func() {
		if ph, ok := v.h.(popups.Host); ok {
			v.participants(ph, title, i18n.LongDate(i18n.Locale(), e.Start, now)+" · "+clock(e.Start)+" – "+clock(e.End), people)
		}
	}
	for joinC.Clicked(gtx) {
		join()
	}
	for faceC.Clicked(gtx) {
		who()
	}
	for moreC.Clicked(gtx) {
		v.upcomingMenu(gtx, e, soon, len(people) > 0, moreC, join, who)
	}
	right := recordTo(gtx, func(gtx C) D {
		gtx.Constraints = layout.Constraints{Max: image.Pt(B, 1<<20)}
		var kids []layout.FlexChild
		if soon {
			kids = append(kids, layout.Rigid(func(gtx C) D { return v.startButton(gtx, joinC, e.Mine, left) }))
		}
		if len(people) > 0 && B >= gtx.Dp(hdRowFacepile) {
			if len(kids) > 0 {
				kids = append(kids, hgap(8))
			}
			kids = append(kids, layout.Rigid(func(gtx C) D {
				return v.faces(gtx, faceC, people, v.tok("dt_color-base-pry"), []popups.TipLine{{Text: nsHuddles.T("See participants")}})
			}))
		}
		if len(kids) == 0 {
			return D{}
		}
		return row(gtx, layout.Middle, kids...)
	})
	text := recordTo(gtx, func(gtx C) D {
		gtx.Constraints = layout.Constraints{Max: image.Pt(rowTextWidth(gtx, B, right.d.Size.X), 1<<20)}
		sec := v.tok("dt_color-content-sec")
		when := clock(e.Start) + " – " + clock(e.End)
		if !soon {
			when = i18n.LongDate(i18n.Locale(), e.Start, now)
		}
		line := []layout.FlexChild{layout.Rigid(func(gtx C) D { return v.label(gtx, 13, wReg, sec, when) })}
		if !soon {
			line = append(line, layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: 4, Right: 4}.Layout(gtx, func(gtx C) D { return v.dot(gtx, 2, v.tok("dt_color-content-ter")) })
			}), layout.Rigid(func(gtx C) D { return v.label(gtx, 13, wReg, sec, clock(e.Start)+" – "+clock(e.End)) }))
		}
		return col(gtx,
			layout.Rigid(func(gtx C) D { return v.label(gtx, 15, wBold, v.tok("dt_color-content-pry"), title) }),
			layout.Rigid(func(gtx C) D { return row(gtx, layout.Middle, line...) }),
		)
	})
	return v.rowBox(gtx, key, first, last, false, text, right, moreC)
}

// startButton is UpcomingHuddleStartButton: an outline that fills as the start
// comes, "Starts in N mins", and says what a click does under the pointer; in
// the last minute and after it, the green button.
func (v *Huddles) startButton(gtx C, c *widget.Clickable, mine bool, left time.Duration) D {
	start, join := nsHuddles.T("Start Huddle"), nsHuddles.T("Join Huddle")
	count := func(n int) string {
		return nsHuddles.T("{count, plural, =1 {Starts in {minutes} min} other {Starts in {minutes} mins}}", "count", n, "minutes", n)
	}
	wide := 0
	for _, s := range []string{count(10), start} {
		wide = max(wide, v.th.Measure(gtx, 13, wBold, s))
	}
	now := left < upJoin
	label := join
	if now && mine {
		label = start
	}
	if !now {
		label = count(int((left + time.Minute - 1) / time.Minute))
	} else {
		wide = v.th.Measure(gtx, 13, wBold, label)
	}
	return c.Layout(gtx, func(gtx C) D {
		pointerCursor(gtx)
		size := image.Pt(max(gtx.Dp(56), max(wide, v.th.Measure(gtx, 13, wBold, label))+2*gtx.Dp(12)), gtx.Dp(28))
		r, rad := image.Rectangle{Max: size}, gtx.Dp(4)
		bg, green := v.tok("dt_color-base-pry"), v.tok("dt_color-base-inv-hgl-2")
		fg := v.tok("dt_color-content-hgl-2")
		switch {
		case now:
			if c.Hovered() {
				green = v.p.GreenHover
			}
			rrect(gtx, r, rad, green)
			fg = v.tok("dt_color-content-inv-pry")
		case c.Hovered():
			rrect(gtx, r, rad, green)
			label, fg = start, v.tok("dt_color-constants-white")
		default:
			rrect(gtx, r, rad, bg)
			func() {
				defer clipRR(gtx, r, rad, rad, rad, rad).Pop()
				done := 1 - min(max(float64(left)/float64(upSoon), 0), 1)
				fill(gtx, image.Rect(0, 0, int(done*float64(size.X)), size.Y), v.tokOver("dt_color-surf-hgl-2", bg))
			}()
			border(gtx, r, rad, max(1, gtx.Dp(1)), v.tokOver("dt_color-otl-sec", bg))
		}
		gtx.Constraints = layout.Exact(image.Pt(size.X, size.Y-gtx.Dp(1)))
		layout.Center.Layout(gtx, func(gtx C) D { return v.label(gtx, 13, wBold, fg, label) })
		return D{Size: size}
	})
}

// upcomingMenu is UpcomingHuddleOverflowMenuComponent.
func (v *Huddles) upcomingMenu(gtx C, e agenda.Event, soon, people bool, anchor *widget.Clickable, join, who func()) {
	ph, ok := v.h.(popups.Host)
	if !ok {
		return
	}
	var items []popups.MenuItem
	if !soon { // the row has the button
		items = append(items, popups.MenuItem{Key: "join", Label: nsHuddles.T("Join huddle"), Do: join})
	}
	if cp, ok := v.h.(interface{ CopyText(string) }); ok {
		items = append(items, popups.MenuItem{Key: "copy-link", Label: nsHuddles.T("Copy huddle link"), Do: func() {
			cp.CopyText(e.Join)
			v.h.Toast(nsHuddles.T("Huddle link copied"))
		}})
	}
	if people {
		items = append(items, popups.MenuItem{Key: "participants", Label: nsHuddles.T("See participants"), Do: who})
	}
	if len(items) == 0 {
		return
	}
	at := v.buttonRect(anchor, image.Pt(gtx.Dp(28), gtx.Dp(28)))
	ph.ShowOverlay(popups.NewMenuOpts(ph, items, popups.MenuOpts{Anchor: at, Width: 300, Popover: "bottom-left"}))
}
