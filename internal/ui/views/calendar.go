package views

import (
	"cmp"
	"fmt"
	"image"
	"image/color"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/some-du6e/clack/internal/agenda"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/popups"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// The Calendar page: the viewer's meetings over the hours of a day, a week or
// a month. Slack has none; it is for services that keep a calendar.

var nsAgenda = i18n.NS("agenda")

type calMode int

const (
	calDay calMode = iota
	calWork
	calWeek
	calMonth
)

var calModes = []string{"Day", "Work week", "Week", "Month"}

const (
	calHourH  = 48 // dp an hour takes
	calGutter = 60 // dp of the hours' names
	calSnap   = 30 // minutes a click falls on
	calStep   = 15 // minutes a drag falls on
	calSlop   = 6  // minutes a press may slip and still be a click
	calBarH   = 22 // dp a whole day's line takes
	calBars   = 4  // lines of those shown
)

// Calendar is the route "calendar".
type Calendar struct {
	base
	src agenda.Source
	now func() time.Time

	mode calMode
	at   time.Time // any time of what is shown

	// what is shown, laid out again only when it changes
	key    string
	stale  atomic.Bool // the source has something else to say
	days   []time.Time
	events []agenda.Event
	boxes  [][]agenda.Box
	bars   []agenda.Bar
	lines  int
	known  bool
	err    error
	asked  time.Time

	list     widget.List
	scrolled bool
	wake     wake
	clicks   map[string]*widget.Clickable
	modes    []widget.Clickable
	tips     map[string]*popups.TipState
	keyTag   int // the keys' tag
	grid     int // the pointer's tag
	pull     calPull
	drag     calDrag
	grabs    map[string]*calGrab
}

// calPull is a new meeting being drawn over the hours.
type calPull struct {
	on       bool
	id       pointer.ID
	day      int
	from, to int // minutes, from where it was pressed
}

// span is what it covers, in order; a click alone is half an hour.
func (p calPull) span() (from, to int) {
	if d := p.to - p.from; -calStep < d && d < calStep {
		from = p.from / calSnap * calSnap
		return from, min(from+30, 24*60)
	}
	a, b := min(p.from, p.to), max(p.from, p.to)
	return a / calStep * calStep, min((b+calStep-1)/calStep*calStep, 24*60)
}

// calGrab is an event's tag for the pointer that drags it.
type calGrab struct{ _ byte }

// calDrag is a meeting of the viewer's taken somewhere else, or, by its lower
// edge, made longer or shorter.
type calDrag struct {
	on, edge, moved bool
	key             string
	id              pointer.ID
	e               agenda.Event
	day             int       // where it is
	from, to        int       // minutes
	press           f32.Point // where it was taken, over the hours
	toDay           int       // where it would go
	at, end         int
}

// movable is whether the viewer may take e somewhere else: theirs, on one
// day, and not over.
func (v *Calendar) movable(e agenda.Event, now time.Time) bool {
	return e.Mine && !e.Cancelled && !e.Long() && e.End.After(now) && sameDay(e.Start, e.End.Add(-1)) && v.src.Writes()
}

// goTo takes the meeting where the pointer at p, over the hours, has it.
func (d *calDrag) goTo(p f32.Point, cols []int, hourH int) {
	by := int(p.Y-d.press.Y) * 60 / hourH
	if by > -calSlop && by < calSlop && calColumn(cols, p.X) == d.day && !d.moved {
		return
	}
	d.moved = true
	snap := func(m int) int { return (m + calStep/2) / calStep * calStep }
	if d.edge {
		d.at, d.end = d.from, min(max(snap(d.to+by), d.from+calStep), 24*60)
		return
	}
	length := d.to - d.from
	d.toDay = calColumn(cols, p.X)
	d.at = snap(min(max(d.from+by, 0), 24*60-length))
	if d.at+length > 24*60 {
		d.at -= calStep
	}
	d.end = d.at + length
}

// calColumn is the day x is over.
func calColumn(cols []int, x float32) int {
	day := 0
	for day+2 < len(cols) && int(x) >= cols[day+1] {
		day++
	}
	return day
}

// CalendarNow is the calendar's clock; a var for tests.
var CalendarNow = time.Now

func NewCalendar(h Host, src agenda.Source) *Calendar {
	v := &Calendar{base: newBase(h), src: src, now: CalendarNow, mode: calWork, clicks: map[string]*widget.Clickable{}, tips: map[string]*popups.TipState{}, modes: make([]widget.Clickable, len(calModes))}
	v.at = v.now()
	if d := v.at.Weekday(); d == time.Saturday || d == time.Sunday {
		v.mode = calWeek
	}
	return v
}

// Changed has the events read from the source again. Any goroutine.
func (v *Calendar) Changed() {
	v.stale.Store(true)
	v.h.Invalidate()
}

// Show goes to a view: the day, the work week, the week or the month.
func (v *Calendar) Show(mode int) {
	v.mode = calMode(min(max(mode, 0), len(calModes)-1))
	v.h.Invalidate()
}

func (v *Calendar) clk(k string) *widget.Clickable {
	c := v.clicks[k]
	if c == nil {
		c = new(widget.Clickable)
		v.clicks[k] = c
	}
	return c
}

// calDaysOf are the days shown around at.
func calDaysOf(mode calMode, at time.Time, first time.Weekday) []time.Time {
	d, n := agenda.Day(at), 1
	back := func(to time.Weekday) { d = d.AddDate(0, 0, -(int(d.Weekday()-to)+7)%7) }
	switch mode {
	case calWork:
		if d.Weekday() == time.Sunday && first == time.Sunday { // it opens the week ahead
			d = d.AddDate(0, 0, 1)
		}
		back(time.Monday)
		n = 5
	case calWeek:
		back(first)
		n = 7
	case calMonth:
		d = d.AddDate(0, 0, 1-d.Day())
		month := d.Month()
		back(first)
		for n = 28; d.AddDate(0, 0, n).Month() == month; n += 7 {
		}
	}
	out := make([]time.Time, n)
	for i := range out {
		out[i] = d.AddDate(0, 0, i)
	}
	return out
}

// step goes to the days before or after.
func (v *Calendar) step(by int) {
	switch v.mode {
	case calDay:
		v.at = v.at.AddDate(0, 0, by)
	case calMonth:
		v.at = agenda.Day(v.at).AddDate(0, by, 1-v.at.Day())
	default:
		v.at = v.at.AddDate(0, 0, 7*by)
	}
}

// load brings what is shown up to date.
func (v *Calendar) load(now time.Time) {
	key := fmt.Sprint(v.mode, agenda.Day(v.at).Unix(), agenda.Day(now).Unix(), i18n.Locale())
	same := key == v.key
	if same && !v.stale.Load() && now.Sub(v.asked) < 30*time.Second {
		return
	}
	v.stale.Store(false)
	v.key, v.asked = key, now
	v.days = calDaysOf(v.mode, v.at, i18n.WeekStart(i18n.Locale()))
	v.events, v.known, v.err = v.src.Between(v.days[0], v.days[len(v.days)-1].AddDate(0, 0, 1))
	v.boxes = v.boxes[:0]
	if v.mode != calMonth {
		for _, d := range v.days {
			v.boxes = append(v.boxes, agenda.Lay(d, v.events))
		}
		v.bars, v.lines = agenda.Bars(v.days, v.events)
	}
	if !same {
		v.pull = calPull{}
		live := map[string]bool{}
		for _, e := range v.events {
			live[e.ID] = true
		}
		for k := range v.clicks {
			if id, ok := strings.CutPrefix(k, "ev:"); ok && !live[id[strings.Index(id, ":")+1:]] {
				delete(v.clicks, k)
			}
		}
	}
}

func (v *Calendar) Layout(gtx C) D {
	v.frame()
	now := v.now()
	v.actions(gtx, now)
	v.load(now)
	v.wake.schedule(v.h, now, now.Truncate(time.Minute).Add(time.Minute)) // the line of now
	size := gtx.Constraints.Max
	defer clipMax(gtx).Pop()
	event.Op(gtx.Ops, &v.keyTag)
	fill(gtx, image.Rectangle{Max: size}, v.p.Bg)
	top := v.title(gtx)
	part := func(y int, w func(gtx C)) {
		defer clip.Rect(image.Rect(0, y, size.X, size.Y)).Push(gtx.Ops).Pop()
		defer op.Offset(image.Pt(0, y)).Push(gtx.Ops).Pop()
		g := gtx
		g.Constraints = layout.Exact(image.Pt(size.X, max(size.Y-y, 0)))
		w(g)
	}
	if v.mode == calMonth {
		part(top, func(gtx C) { v.month(gtx, now) })
	} else {
		part(top, func(gtx C) { v.hours(gtx, now) })
	}
	if gtx.Focused(&v.keyTag) && v.byKeyboard() {
		in := gtx.Dp(4)
		v.vkRing(gtx, image.Rect(in, top+in, size.X-in, size.Y-in), gtx.Dp(8))
	}
	return D{Size: size}
}

func (v *Calendar) actions(gtx C, now time.Time) {
	for v.clk("today").Clicked(gtx) {
		v.at, v.scrolled = now, false
	}
	for v.clk("back").Clicked(gtx) {
		v.step(-1)
	}
	for v.clk("next").Clicked(gtx) {
		v.step(1)
	}
	for i := range v.modes {
		for v.modes[i].Clicked(gtx) {
			v.mode = calMode(i)
		}
	}
	for v.clk("new").Clicked(gtx) {
		v.next(now)
	}
	v.keys(gtx, now)
}

// next asks for a meeting at the next half hour, or in the morning of the day
// shown.
func (v *Calendar) next(now time.Time) {
	at := nextHalf(now)
	if v.mode == calDay && !sameDay(v.at, now) && v.at.After(now) {
		at = agenda.Day(v.at).Add(9 * time.Hour)
	}
	v.create(at, 30*time.Minute)
}

// nextHalf is the next half hour.
func nextHalf(now time.Time) time.Time {
	return now.Truncate(time.Minute).Add(time.Duration(30-now.Minute()%30) * time.Minute)
}

// calKeys are the page's keys: Google Calendar's, and the arrows. W goes from
// the work week to the whole one and back.
var calKeys = map[string]key.Name{"today": "T", "back": key.NameLeftArrow, "next": key.NameRightArrow, "new": "C"}
var calModeKeys = []key.Name{"D", "W", "W", "M"}

// keys takes them while nothing else has the focus: a press on the page, or a
// dialog that closed, gives it back.
func (v *Calendar) keys(gtx C, now time.Time) {
	if o, ok := v.h.(interface{ OverlayOpen() bool }); gtx.Focused(nil) && (!ok || !o.OverlayOpen()) {
		gtx.Execute(key.FocusCmd{Tag: &v.keyTag})
	}
	fs := []event.Filter{key.FocusFilter{Target: &v.keyTag}, pointer.Filter{Target: &v.keyTag, Kinds: pointer.Press}}
	for _, k := range calKeys {
		fs = append(fs, key.Filter{Focus: &v.keyTag, Name: k})
	}
	for _, k := range []key.Name{"D", "W", "M"} {
		fs = append(fs, key.Filter{Focus: &v.keyTag, Name: k})
	}
	for {
		ev, ok := gtx.Event(fs...)
		if !ok {
			return
		}
		switch e := ev.(type) {
		case pointer.Event:
			if !gtx.Focused(&v.keyTag) {
				gtx.Execute(key.FocusCmd{Tag: &v.keyTag})
			}
		case key.Event:
			if e.State != key.Press {
				continue
			}
			switch e.Name {
			case calKeys["today"]:
				v.at, v.scrolled = now, false
			case calKeys["back"]:
				v.step(-1)
			case calKeys["next"]:
				v.step(1)
			case calKeys["new"]:
				v.next(now)
			case "D":
				v.mode = calDay
			case "W":
				if v.mode == calWork {
					v.mode = calWeek
				} else {
					v.mode = calWork
				}
			case "M":
				v.mode = calMonth
			}
			v.h.Invalidate()
		}
	}
}

// tip says what a button does and which key does it.
func (v *Calendar) tip(gtx C, name string, over bool, size image.Point, says string, k key.Name) {
	t := v.tips[name]
	if t == nil {
		t = new(popups.TipState)
		v.tips[name] = t
	}
	hint := string(k)
	switch k {
	case key.NameLeftArrow:
		hint = "Left"
	case key.NameRightArrow:
		hint = "Right"
	}
	popups.Tooltip(gtx, v.th, t, over, size, popups.Below, says, hint)
}

// tipped is a button of the bar with its tip.
func (v *Calendar) tipped(name, says string, w W) W {
	return func(gtx C) D {
		d := w(gtx)
		v.tip(gtx, name, v.clk(name).Hovered(), d.Size, says, calKeys[name])
		return d
	}
}

// create opens the form of a new meeting.
func (v *Calendar) create(at time.Time, length time.Duration) {
	c := v.h.Core()
	if c == nil || !v.src.Writes() {
		return
	}
	token := c.Interactive().ClientToken()
	go v.src.New(token, at, length)
}

// Shown is what the page shows, as its bar says it (tests).
func (v *Calendar) Shown() string { return v.period() }

// period is what is shown, in words: "March 2026".
func (v *Calendar) period() string {
	loc := i18n.Locale()
	if v.mode == calDay {
		return upperFirst(i18n.Weekday(loc, v.at, false)) + ", " + i18n.CalendarDate(loc, v.at, i18n.CalendarOpts{})
	}
	first, last := v.days[0], v.days[len(v.days)-1]
	if v.mode == calMonth {
		first = v.at
		last = v.at
	}
	name := func(t time.Time, f string) string { return upperFirst(i18n.FormatDayjs(loc, t, f)) }
	switch {
	case first.Month() == last.Month():
		return name(first, "MMMM YYYY")
	case first.Year() == last.Year():
		return name(first, "MMM") + " – " + name(last, "MMM YYYY")
	}
	return name(first, "MMM YYYY") + " – " + name(last, "MMM YYYY")
}

func upperFirst(s string) string {
	for i, r := range s {
		if i > 0 {
			return strings.ToUpper(s[:i]) + s[i:]
		}
		_ = r
	}
	return strings.ToUpper(s)
}

// title is the page's bar; its height is returned.
func (v *Calendar) title(gtx C) int {
	h, w := gtx.Dp(56), gtx.Constraints.Max.X
	g := gtx
	g.Constraints = layout.Exact(image.Pt(w, h))
	if len(v.days) == 0 {
		return h
	}
	narrow := w < gtx.Dp(760)
	inset(0, 16, 0, 20, func(gtx C) D {
		mid := layout.Middle
		ch := []layout.FlexChild{
			layout.Rigid(v.tipped("today", nsAgenda.T("Go to today"), func(gtx C) D {
				return v.button(gtx, v.clk("today"), btnOutline, true, nsAgenda.T("Today"))
			})), hgap(8),
			layout.Rigid(v.tipped("back", nsAgenda.T("Earlier days"), func(gtx C) D {
				return v.iconButton(gtx, v.clk("back"), "chevron-left", 28, 18, v.p.Sec)
			})),
			layout.Rigid(v.tipped("next", nsAgenda.T("Later days"), func(gtx C) D {
				return v.iconButton(gtx, v.clk("next"), "chevron-right", 28, 18, v.p.Sec)
			})), hgap(8),
			layout.Flexed(1, func(gtx C) D {
				w := gtx.Constraints.Max.X
				gtx.Constraints.Min.X, gtx.Constraints.Max.X = 0, w-gtx.Dp(12)
				d := v.label(gtx, 18, wBlack, v.p.TitleText, v.period())
				d.Size.X = w
				return d
			}),
			layout.Rigid(v.modeButtons),
		}
		if v.src.Writes() {
			name := nsAgenda.T("New meeting")
			if narrow {
				name = "+"
			}
			ch = append(ch, hgap(12), layout.Rigid(v.tipped("new", nsAgenda.T("New meeting"), func(gtx C) D {
				return v.button(gtx, v.clk("new"), btnPrimary, true, name)
			})))
		}
		return row(gtx, mid, ch...)
	})(g)
	fill(gtx, image.Rect(0, h-max(1, gtx.Dp(1)), w, h), v.p.Border)
	return h
}

func (v *Calendar) modeButtons(gtx C) D {
	x, h := 0, gtx.Dp(28)
	widths := make([]int, len(calModes))
	total := 0
	for i, m := range calModes {
		widths[i] = v.th.Measure(gtx, 13, wBold, nsAgenda.T(m)) + 2*gtx.Dp(10)
		total += widths[i]
	}
	rrect(gtx, image.Rect(0, 0, total, h), gtx.Dp(8), v.p.Track)
	for i, m := range calModes {
		func() {
			defer op.Offset(image.Pt(x, 0)).Push(gtx.Ops).Pop()
			g := gtx
			g.Constraints = layout.Exact(image.Pt(widths[i], h))
			v.modes[i].Layout(g, func(gtx C) D {
				pointerCursor(gtx)
				r, fg := image.Rectangle{Max: gtx.Constraints.Max}, v.p.Sec
				if calMode(i) == v.mode {
					rrect(gtx, r, gtx.Dp(8), v.p.Bg)
					border(gtx, r, gtx.Dp(8), max(1, gtx.Dp(1)), v.p.BorderStr)
					fg = v.p.Text
				}
				return layout.Center.Layout(gtx, func(gtx C) D { return v.label(gtx, 13, wBold, fg, nsAgenda.T(m)) })
			})
			v.tip(gtx, m, v.modes[i].Hovered(), g.Constraints.Max, nsAgenda.T(m), calModeKeys[i])
		}()
		x += widths[i]
	}
	return D{Size: image.Pt(total, h)}
}

// say is why there is nothing to see, over the page.
func (v *Calendar) say(gtx C) {
	s := ""
	switch {
	case v.err != nil && !v.known:
		s = nsAgenda.T("Your calendar can’t be read now. Tack keeps trying.")
	case v.err != nil:
		s = nsAgenda.T("Couldn’t update the calendar. What you see may be old.")
	case !v.known:
		s = nsAgenda.T("Reading your calendar…")
	default:
		return
	}
	w := v.th.Measure(gtx, 13, wBold, s) + 2*gtx.Dp(14)
	h := gtx.Dp(32)
	at := image.Pt((gtx.Constraints.Max.X-w)/2, gtx.Constraints.Max.Y-h-gtx.Dp(20))
	defer op.Offset(at).Push(gtx.Ops).Pop()
	r := image.Rect(0, 0, w, h)
	theme.Shadow(gtx, r, h/2, gtx.Dp(6), theme.WithAlpha(v.th.C.PanelShadow, 0x30))
	rrect(gtx, r, h/2, v.p.Surface)
	border(gtx, r, h/2, max(1, gtx.Dp(1)), v.p.Border)
	g := gtx
	g.Constraints = layout.Exact(r.Max)
	layout.Center.Layout(g, func(gtx C) D { return v.label(gtx, 13, wBold, v.p.Sec, s) })
}

// put draws w in r.
func put(gtx C, r image.Rectangle, w W) {
	if r.Empty() {
		return
	}
	defer clip.Rect(r).Push(gtx.Ops).Pop()
	defer op.Offset(r.Min).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Constraints{Max: r.Size()}
	w(gtx)
}

// ---- hours ----

func (v *Calendar) hours(gtx C, now time.Time) {
	w, line := gtx.Constraints.Max.X, max(1, gtx.Dp(1))
	gut := gtx.Dp(calGutter)
	n := len(v.days)
	cols := make([]int, n+1) // where each day starts
	for i := range cols {
		cols[i] = gut + (w-gut-gtx.Dp(12))*i/n
	}
	// the days' names
	y := gtx.Dp(54)
	for i, d := range v.days {
		v.dayName(gtx, image.Rect(cols[i], 0, cols[i+1], y), d, now)
	}
	// whole days
	shown := min(v.lines, calBars)
	bh := gtx.Dp(calBarH)
	for _, b := range v.bars {
		if b.Line >= calBars {
			continue
		}
		r := image.Rect(cols[b.First]+gtx.Dp(2), y+b.Line*bh, cols[b.Last+1]-gtx.Dp(2), y+(b.Line+1)*bh-gtx.Dp(2))
		v.event(gtx, fmt.Sprintf("ev:bar:%s", b.ID), b.Event, r, now, false, nil)
	}
	y += shown * bh
	if hidden := v.lines - shown; hidden > 0 {
		put(gtx, image.Rect(gtx.Dp(8), y-bh, gut, y), func(gtx C) D { return v.label(gtx, 11, wBold, v.p.Faint, "+"+strconv.Itoa(hidden)) })
	}
	y += gtx.Dp(6)
	fill(gtx, image.Rect(0, y-line, w, y), v.p.Border)

	hourH := gtx.Dp(calHourH)
	g := gtx
	g.Constraints = layout.Exact(image.Pt(w, max(gtx.Constraints.Max.Y-y, 0)))
	if !v.scrolled { // the morning, or what is on now
		v.scrolled = true
		h := 8 * 60
		if slices.ContainsFunc(v.days, func(d time.Time) bool { return sameDay(d, now) }) {
			h = min(now.Hour()*60-60, 18*60)
		}
		v.list.Position = layout.Position{BeforeEnd: true, Offset: max(min(h, 24*60-g.Constraints.Max.Y*60/hourH)*hourH/60-gtx.Dp(8), 0)}
	}
	defer op.Offset(image.Pt(0, y)).Push(gtx.Ops).Pop()
	defer clip.Rect{Max: g.Constraints.Max}.Push(gtx.Ops).Pop()
	v.scrollList(g, &v.list, 1, func(gtx C, _ int) D {
		pad := gtx.Dp(8)
		size := image.Pt(w, 24*hourH+2*pad)
		defer op.Offset(image.Pt(0, pad)).Push(gtx.Ops).Pop()
		v.pointer(gtx, cols, hourH, now)
		for i, d := range v.days {
			if wd := d.Weekday(); n > 1 && (wd == time.Saturday || wd == time.Sunday) {
				fill(gtx, image.Rect(cols[i], -pad, cols[i+1], size.Y), v.p.Page)
			}
		}
		for h := range 25 {
			fill(gtx, image.Rect(gut-gtx.Dp(6), h*hourH, cols[n], h*hourH+line), v.p.Border)
			if h > 0 && h < 24 {
				s := v.hourName(h)
				tw := v.th.Measure(gtx, 11, wReg, s)
				put(gtx, image.Rect(gut-gtx.Dp(12)-tw, h*hourH-gtx.Dp(8), gut, h*hourH+gtx.Dp(8)), func(gtx C) D { return v.label(gtx, 11, wReg, v.p.Meta, s) })
			}
		}
		for i := range cols {
			fill(gtx, image.Rect(cols[i], -pad, cols[i]+line, size.Y), v.p.Border)
		}
		// now: its line goes behind the meetings, whose names it would cross
		ny, today := (now.Hour()*60+now.Minute())*hourH/60, slices.IndexFunc(v.days, func(d time.Time) bool { return sameDay(d, now) })
		if today >= 0 {
			fill(gtx, image.Rect(cols[today], ny-gtx.Dp(1), cols[today+1], ny+gtx.Dp(1)), v.p.Red)
		}
		for i, boxes := range v.boxes {
			cw := cols[i+1] - cols[i] - gtx.Dp(8)
			for _, b := range boxes {
				x := cols[i] + gtx.Dp(2)
				r := image.Rect(x+cw*b.Col/b.Of, b.From*hourH/60+line, x+cw*(b.Col+b.Span)/b.Of-gtx.Dp(1), b.To*hourH/60-line)
				key := fmt.Sprintf("ev:%d:%s", i, b.ID)
				var over func(gtx C)
				if v.movable(b.Event, now) {
					over = v.grab(gtx, key, b, i, r, cols, hourH)
				}
				v.event(gtx, key, b.Event, r, now, true, over)
			}
		}
		if d := &v.drag; d.on && d.moved && d.toDay < n {
			v.ghost(gtx, cols, hourH, d.toDay, d.at, d.end, cmp.Or(d.e.Title, nsAgenda.T("(no title)")))
		}
		if v.pull.on && v.pull.day < n {
			v.pulled(gtx, cols, hourH)
		}
		if today >= 0 {
			theme.Circle(gtx, image.Pt(cols[today], ny), gtx.Dp(10), v.p.Red)
		}
		return D{Size: size}
	})
	v.say(g)
}

func (v *Calendar) hourName(h int) string {
	t := time.Date(2026, 1, 1, h, 0, 0, 0, time.UTC)
	return clock(t)
}

func (v *Calendar) dayName(gtx C, r image.Rectangle, d, now time.Time) {
	today := sameDay(d, now)
	fg, muted := v.p.Text, v.p.Muted
	if today {
		muted = v.p.Accent
	}
	put(gtx, r, func(gtx C) D {
		gtx.Constraints.Min = gtx.Constraints.Max
		return layout.Center.Layout(gtx, func(gtx C) D {
			name := strings.TrimSuffix(i18n.Weekday(i18n.Locale(), d, true), ".")
			return row(gtx, layout.Middle,
				layout.Rigid(func(gtx C) D { return v.label(gtx, 12, wBold, muted, upperFirst(name)) }), hgap(6),
				layout.Rigid(func(gtx C) D {
					s := gtx.Dp(28)
					if today {
						theme.Circle(gtx, image.Pt(s/2, s/2), s, v.p.Accent)
						fg = v.p.AccentText
					}
					g := gtx
					g.Constraints = layout.Exact(image.Pt(s, s))
					return layout.Center.Layout(g, func(gtx C) D { return v.label(gtx, 16, wBold, fg, strconv.Itoa(d.Day())) })
				}))
		})
	})
}

// pointer follows a click or a drag over the free hours.
func (v *Calendar) pointer(gtx C, cols []int, hourH int, now time.Time) {
	if !v.src.Writes() {
		return
	}
	area := image.Rect(cols[0], 0, cols[len(cols)-1], 24*hourH)
	st := clip.Rect(area).Push(gtx.Ops)
	event.Op(gtx.Ops, &v.grid)
	st.Pop()
	for {
		e, ok := gtx.Event(pointer.Filter{Target: &v.grid, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
		if !ok {
			break
		}
		pe, ok := e.(pointer.Event)
		if !ok {
			continue
		}
		minute := min(max(int(pe.Position.Y)*60/hourH, 0), 24*60-1)
		switch pe.Kind {
		case pointer.Press:
			if pe.Source == pointer.Mouse && pe.Buttons != pointer.ButtonPrimary || v.pull.on {
				continue
			}
			v.pull = calPull{on: true, id: pe.PointerID, day: calColumn(cols, pe.Position.X), from: minute, to: minute}
		case pointer.Drag:
			if v.pull.on && pe.PointerID == v.pull.id {
				v.pull.to = minute
			}
		case pointer.Release:
			if !v.pull.on || pe.PointerID != v.pull.id {
				continue
			}
			v.pull.to = minute
			from, to := v.pull.span()
			d := v.days[v.pull.day]
			v.pull = calPull{}
			v.create(time.Date(d.Year(), d.Month(), d.Day(), 0, from, 0, 0, d.Location()), time.Duration(to-from)*time.Minute)
		case pointer.Cancel:
			v.pull = calPull{}
		}
	}
}

func (v *Calendar) pulled(gtx C, cols []int, hourH int) {
	from, to := v.pull.span()
	v.ghost(gtx, cols, hourH, v.pull.day, from, to, "")
}

// ghost is a meeting where it would be.
func (v *Calendar) ghost(gtx C, cols []int, hourH, i, from, to int, title string) {
	r := image.Rect(cols[i]+gtx.Dp(2), from*hourH/60, cols[i+1]-gtx.Dp(6), to*hourH/60)
	rrect(gtx, r, gtx.Dp(6), theme.Mix(v.p.Bg, v.p.Link, .25))
	border(gtx, r, gtx.Dp(6), max(1, gtx.Dp(1)), v.p.Link)
	d := v.days[i]
	at := func(m int) string { return clock(time.Date(d.Year(), d.Month(), d.Day(), 0, m, 0, 0, d.Location())) }
	s := at(from) + " – " + at(to)
	if title != "" && r.Dy() < gtx.Dp(38) { // one line: when matters more
		s, title = s+", "+title, ""
	}
	put(gtx, r.Inset(gtx.Dp(4)), func(gtx C) D {
		return col(gtx,
			layout.Rigid(func(gtx C) D { return v.label(gtx, 12, wBold, v.p.Text, s) }),
			layout.Rigid(func(gtx C) D {
				if title == "" {
					return D{}
				}
				return v.label(gtx, 12, wReg, v.p.Text, title)
			}))
	})
}

// grab follows a drag of the event key, drawn at r over the hours of day i.
// It reads the pointer before the event does, which so knows a drag's end
// from a click; what it returns is laid out inside the event.
func (v *Calendar) grab(gtx C, key string, b agenda.Box, i int, r image.Rectangle, cols []int, hourH int) func(gtx C) {
	tag := v.grabs[key]
	if tag == nil {
		if v.grabs == nil {
			v.grabs = map[string]*calGrab{}
		}
		tag = new(calGrab)
		v.grabs[key] = tag
	}
	edge := min(gtx.Dp(8), r.Dy()/3)
	over := func(gtx C) {
		defer clip.Rect{Max: r.Size()}.Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, tag)
		defer clip.Rect(image.Rect(0, r.Dy()-edge, r.Dx(), r.Dy())).Push(gtx.Ops).Pop()
		pointer.CursorRowResize.Add(gtx.Ops)
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: tag, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
		if !ok {
			return over
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		p := pe.Position.Add(f32.Pt(float32(r.Min.X), float32(r.Min.Y)))
		d := &v.drag
		mine := d.on && d.key == key && pe.PointerID == d.id
		switch pe.Kind {
		case pointer.Press:
			if d.on || pe.Source == pointer.Mouse && pe.Buttons != pointer.ButtonPrimary {
				continue
			}
			length := int(b.End.Sub(b.Start) / time.Minute)
			*d = calDrag{on: true, key: key, id: pe.PointerID, e: b.Event, day: i, toDay: i, press: p,
				edge: int(pe.Position.Y) >= r.Dy()-edge, from: b.Start.Hour()*60 + b.Start.Minute()}
			d.to = d.from + length
			d.at, d.end = d.from, d.to
		case pointer.Drag:
			if mine {
				d.goTo(p, cols, hourH)
			}
		case pointer.Release:
			if !mine {
				continue
			}
			d.goTo(p, cols, hourH)
			v.drop()
		case pointer.Cancel:
			if d.key == key {
				d.on = false
			}
		}
	}
}

// drop asks to move the meeting where it was left. moved stays, for the
// click the same release makes.
func (v *Calendar) drop() {
	d := &v.drag
	d.on = false
	c := v.h.Core()
	if c == nil || !d.moved || d.toDay >= len(v.days) || d.toDay == d.day && d.at == d.from && d.end == d.to {
		return
	}
	day, length := v.days[d.toDay], time.Duration(0)
	if d.edge {
		length = time.Duration(d.end-d.at) * time.Minute
	}
	token, id := c.Interactive().ClientToken(), d.e.ID
	at := time.Date(day.Year(), day.Month(), day.Day(), 0, d.at, 0, 0, day.Location())
	go v.src.Move(token, id, at, length)
}

// ---- an event ----

// calLook is how an event is drawn: what waits for an answer is only an
// outline, what is over or declined fades.
type calLook struct {
	bg, edge, fg color.NRGBA
	line, struck bool
}

func (v *Calendar) look(e agenda.Event, now time.Time) calLook {
	base := v.p.Link
	if e.Mine {
		base = v.p.Accent
	}
	l := calLook{bg: theme.Mix(v.p.Bg, base, .16), edge: base, fg: v.p.Text}
	switch {
	case e.Cancelled || e.Answer == "declined":
		l = calLook{bg: v.p.Bg, edge: v.p.Faint, fg: v.p.Faint, line: true, struck: true}
	case e.Answer == "" || e.Answer == "tentative":
		l.bg, l.line = v.p.Bg, true
	}
	if !e.End.After(now) && !l.struck {
		l.bg, l.edge, l.fg = theme.Mix(v.p.Bg, l.bg, .55), theme.Mix(v.p.Bg, l.edge, .5), v.p.Muted
	}
	return l
}

// event draws e at r; over is laid out on it, inside its button.
func (v *Calendar) event(gtx C, key string, e agenda.Event, r image.Rectangle, now time.Time, timed bool, over func(gtx C)) {
	if r.Dx() < 4 || r.Dy() < 4 {
		return
	}
	c := v.clk(key)
	for c.Clicked(gtx) {
		if v.drag.moved && v.drag.key == key { // the end of a drag
			v.drag.moved = false
			continue
		}
		v.details(e)
	}
	l := v.look(e, now)
	if v.drag.on && v.drag.moved && v.drag.key == key { // it is elsewhere now
		l.bg, l.edge, l.fg = theme.Mix(v.p.Bg, l.bg, .55), theme.Mix(v.p.Bg, l.edge, .5), v.p.Muted
	}
	defer op.Offset(r.Min).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(r.Size())
	c.Layout(gtx, func(gtx C) D {
		pointerCursor(gtx)
		size := gtx.Constraints.Max
		full, rad := image.Rectangle{Max: size}, min(gtx.Dp(5), size.Y/2)
		bg := l.bg
		if c.Hovered() {
			bg = theme.Mix(bg, l.edge, .12)
		}
		rrect(gtx, full, rad, v.p.Bg) // a gap to what is beside it
		rrect(gtx, full, rad, bg)
		if l.line {
			border(gtx, full, rad, max(1, gtx.Dp(1)), l.edge)
		}
		func() { // the strip has the box's corners
			defer clip.UniformRRect(full, rad).Push(gtx.Ops).Pop()
			fill(gtx, image.Rect(0, 0, gtx.Dp(4), size.Y), l.edge)
		}()
		title := cmp.Or(e.Title, nsAgenda.T("(no title)"))
		times := clock(e.Start)
		in := image.Rect(gtx.Dp(8), 0, size.X-gtx.Dp(3), size.Y)
		lh := gtx.Dp(16)
		switch {
		case !timed || size.Y < 2*lh+gtx.Dp(2): // one line
			sz := unit.Sp(12)
			if size.Y < lh {
				sz = 10
			}
			s := title
			if timed {
				s += ", " + times
			}
			put(gtx, in, func(gtx C) D {
				gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
				return layout.W.Layout(gtx, func(gtx C) D { return v.struck(gtx, sz, wBold, l, s) })
			})
		default:
			lines := max((size.Y-lh-gtx.Dp(4))/lh, 1)
			put(gtx, in.Inset(gtx.Dp(2)), func(gtx C) D {
				ch := []layout.FlexChild{
					layout.Rigid(func(gtx C) D {
						if l.struck {
							return v.struck(gtx, 12, wBold, l, title)
						}
						return v.para(gtx, 12, 16, wBold, l.fg, min(lines, 3), title)
					}),
					layout.Rigid(func(gtx C) D {
						s := times + " – " + clock(e.End)
						if e.Place != "" {
							s += ", " + e.Place
						}
						return v.label(gtx, 11, wReg, l.fg, s)
					})}
				return col(gtx, ch...)
			})
		}
		if over != nil {
			over(gtx)
		}
		return D{Size: size}
	})
}

// struck is a line of text, crossed out when l says so.
func (v *Calendar) struck(gtx C, size unit.Sp, w font.Weight, l calLook, s string) D {
	d := v.label(gtx, size, w, l.fg, s)
	if l.struck {
		y := d.Size.Y / 2
		fill(gtx, image.Rect(0, y, d.Size.X, y+max(1, gtx.Dp(1))), l.fg)
	}
	return d
}

// ---- month ----

func (v *Calendar) month(gtx C, now time.Time) {
	w, line := gtx.Constraints.Max.X, max(1, gtx.Dp(1))
	names := gtx.Dp(28)
	h := gtx.Constraints.Max.Y - names
	weeks := len(v.days) / 7
	x := func(i int) int { return w * i / 7 }
	y := func(i int) int { return names + h*i/weeks }
	for i := range 7 {
		s := upperFirst(strings.TrimSuffix(i18n.Weekday(i18n.Locale(), v.days[i], true), "."))
		put(gtx, image.Rect(x(i), 0, x(i+1), names), func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			return layout.Center.Layout(gtx, func(gtx C) D { return v.label(gtx, 12, wBold, v.p.Muted, s) })
		})
	}
	rowH := gtx.Dp(20)
	for i, d := range v.days {
		cell := image.Rect(x(i%7), y(i/7), x(i%7+1), y(i/7+1))
		if d.Month() != v.at.Month() {
			fill(gtx, cell, v.p.Page)
		}
		fill(gtx, image.Rect(cell.Min.X, cell.Min.Y, cell.Max.X, cell.Min.Y+line), v.p.Border)
		fill(gtx, image.Rect(cell.Max.X-line, cell.Min.Y, cell.Max.X, cell.Max.Y), v.p.Border)
		day := v.clk("day:" + strconv.Itoa(i))
		for day.Clicked(gtx) {
			v.at, v.mode, v.scrolled = d, calDay, false
		}
		head := gtx.Dp(28)
		put(gtx, image.Rect(cell.Min.X+gtx.Dp(4), cell.Min.Y+gtx.Dp(2), cell.Min.X+gtx.Dp(4)+head, cell.Min.Y+gtx.Dp(2)+gtx.Dp(24)), func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			return day.Layout(gtx, func(gtx C) D {
				pointerCursor(gtx)
				s, fg := gtx.Constraints.Max, v.p.Text
				switch {
				case sameDay(d, now):
					theme.Circle(gtx, image.Pt(s.X/2, s.Y/2), s.Y, v.p.Accent)
					fg = v.p.AccentText
				case day.Hovered():
					theme.Circle(gtx, image.Pt(s.X/2, s.Y/2), s.Y, v.p.Chip)
				case d.Month() != v.at.Month():
					fg = v.p.Faint
				}
				return layout.Center.Layout(gtx, func(gtx C) D { return v.label(gtx, 13, wBold, fg, strconv.Itoa(d.Day())) })
			})
		})
		var on []agenda.Event
		for _, e := range v.events {
			if e.On(d) {
				on = append(on, e)
			}
		}
		slices.SortStableFunc(on, func(a, b agenda.Event) int { return cmp.Compare(boolInt(b.Long()), boolInt(a.Long())) })
		top := cell.Min.Y + head
		fit := max((cell.Max.Y-top-gtx.Dp(2))/rowH, 0)
		show := len(on)
		if show > fit {
			show = max(fit-1, 0)
		}
		for k, e := range on[:show] {
			r := image.Rect(cell.Min.X+gtx.Dp(3), top+k*rowH, cell.Max.X-gtx.Dp(4), top+(k+1)*rowH-gtx.Dp(2))
			v.event(gtx, fmt.Sprintf("ev:%d:%s", i, e.ID), e, r, now, !e.Long(), nil)
		}
		if rest := len(on) - show; rest > 0 && fit > 0 {
			more := v.clk("more:" + strconv.Itoa(i))
			for more.Clicked(gtx) {
				v.at, v.mode, v.scrolled = d, calDay, false
			}
			put(gtx, image.Rect(cell.Min.X+gtx.Dp(8), top+show*rowH, cell.Max.X, top+(show+1)*rowH), func(gtx C) D {
				return v.linkButton(gtx, more, 12, nsAgenda.T("{count} more", "count", rest))
			})
		}
	}
	v.say(gtx)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
