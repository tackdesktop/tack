package ui

import (
	"cmp"
	"context"
	"image"
	"log"
	"reflect"
	"slices"
	"time"

	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/widget"

	"github.com/some-du6e/clack/internal/ui/composer"
	"github.com/some-du6e/clack/internal/ui/popups"
	"github.com/some-du6e/clack/internal/ui/richview"
	"github.com/some-du6e/clack/internal/ui/slackc"
	"github.com/some-du6e/clack/internal/ui/tabstops"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// The window's sections (Slack's SectionNavigationManager over its
// ManagedFocusContainers, client-boot-shared DNJ4's order):
//
//   - F6, and ⌃⌘→ on macOS, goes to the next section, Shift+F6 and ⌃⌘← to the
//     previous one, from the last to the first. A section takes the focus where it
//     was last in it, if that is still there, else where it begins: the sidebar's
//     list, the tab shown of the rail, the message field of a conversation.
//   - Tab stays in the section and goes round it (ManagedTabNavigationContainer's
//     hidden tab stops). Going round the same one again and again tells how to leave
//     it (ContextualHelpForSectionNavigationModal): at the fourth in a row, once,
//     and at the first where the account's preference asks for it.
//   - A toolbar and the tabs are one stop (Toolbar TnOB): the arrows go through
//     their buttons, from end to end and no further, and Home and End to its ends.
//   - A list is one stop too, and then the buttons of its active row.
//
// What is open over the window (a dialog, a menu) has no sections, and Tab to itself
// (react-modal's scopeTab): one that doesn't say its order goes round what it draws.

// sectionOrder is getFocusableSections' by index.
var sectionOrder = []string{secTop, secBanner, secSwitcher, secRail, secSidebar, secPrimary, secSecondary, secSplit, secStrip, secDock}

const (
	secTop       = "top"
	secBanner    = "banner"
	secSwitcher  = "switcher"
	secRail      = "rail"
	secSidebar   = "sidebar"
	secPrimary   = "primary"
	secSecondary = "secondary"
	secSplit     = "split"
	secStrip     = "strip"
	secDock      = "dock"
	secOver      = "over" // what is open over the window: none of them, and no F6
)

// tabRoundsToHelp is ManagedFocusContainer's tabCountToShowContextualHelp.
const tabRoundsToHelp = 4

// sectionNav is where the focus is among them.
type sectionNav struct {
	top, rail, strip, tabs tabstops.Bar
	want                   int       // F6: 1 to the next section, -1 to the previous one
	seen                   event.Tag // the focus last frame
	at                     string    // the section that had it last
	last                   map[string]event.Tag
	rounds                 int // Tabs in a row that went round the section
	told                   bool
	order                  []event.Tag
	pane                   int // where in order the pane at the side ends
	// what the main pane and those beside it are laid out in (tabstops.Mark)
	inPrimary, inSecondary, inSplit paneMark
	over                            *shellLayer // what has Tab to itself
}

// paneMark is a tag for a pane.
type paneMark struct{ _ byte }

// tabStop is somewhere Tab gets to.
type tabStop struct {
	tag event.Tag
	sec string
}

// stepSection is F6.
func (a *App) stepSection(by int) { a.nav.want = by; a.Invalidate() }

// sectionOf is the section t is in, drawn in at; r is where it is on the screen.
func (a *App) sectionOf(gtx layout.Context, t event.Tag, r image.Rectangle) string {
	switch {
	case a.nav.top.Has(t):
		return secTop
	case a.nav.rail.Has(t):
		return secRail
	case a.nav.strip.Has(t):
		return secStrip
	case t == event.Tag(a.clicks.get("rail.team")):
		return secSwitcher
	case t == event.Tag(&a.sidebar.rz.drag), t == event.Tag(&a.sbWide.rz.drag), t == event.Tag(&a.sbXWide.rz.drag):
		return secSidebar
	case t == event.Tag(&a.secondary.rz.drag):
		return secSecondary
	case t == event.Tag(&a.split.rz.drag):
		return secSplit
	}
	p := r.Min.Add(r.Max).Div(2)
	sz := gtx.Constraints.Max
	switch {
	case gtx.Source.Within(t, &a.nav.inSecondary):
		return secSecondary
	case gtx.Source.Within(t, &a.nav.inSplit):
		return secSplit
	case p.Y < gtx.Dp(theme.TopNavH):
		return secTop
	case a.own != nil: // a conversation's own window has nothing else
		return secPrimary
	case p.Y >= sz.Y-a.calling().DockHeight(gtx):
		return secDock
	case a.bbmOn() && p.Y >= a.primaryOrigin.Y: // it has no rail, and one container
		return secPrimary
	case !a.bbmOn() && p.X < gtx.Dp(theme.RailW):
		return secRail
	case p.Y < a.primaryOrigin.Y:
		return secBanner
	case p.X < a.primaryOrigin.X:
		return secSidebar
	}
	for _, rz := range []event.Tag{&a.sbWide.rz.drag, &a.sbXWide.rz.drag} {
		if edge, _, ok := gtx.Source.AreaBounds(rz); ok && p.X < edge.Max.X {
			return secSidebar // the list of a page that has its own (DMs, Activity)
		}
	}
	return secPrimary
}

// covered reports whether t, drawn in at, isn't there to be seen in a narrow window: it
// is under the pane at the side, which takes the conversation's place, or in a pane that
// has no room. What was drawn after the pane is over it.
func (a *App) covered(gtx layout.Context, t event.Tag, at image.Rectangle) bool {
	src := gtx.Source
	of := func(mark *paneMark) (in, room bool, shown image.Rectangle) {
		_, shown, _ = src.AreaBounds(mark)
		return src.Within(t, mark), shown.Dx() >= gtx.Dp(16), shown
	}
	if _, edge := t.(*gesture.Drag); edge {
		_, shown, _ := src.AreaBounds(t)
		return shown.Empty()
	}
	in, room, pane := of(&a.nav.inSecondary)
	if in {
		return !room
	}
	if in, room, _ := of(&a.nav.inPrimary); in && !room {
		return true
	}
	pane.Min.X -= gtx.Dp(2) // its border
	return room && !at.Empty() && at.In(pane) && slices.Index(a.nav.order, t) < a.nav.pane
}

// tabStops are where Tab gets to, in order: as they were drawn, a bar at once and
// before the field it is over, and of a list its focus and its active row's.
func (a *App) tabStops(gtx layout.Context) []tabStop {
	n := &a.nav
	src := gtx.Source
	n.order = src.AppendFocusOrder(n.order[:0])
	n.pane = 0
	for i, t := range n.order {
		if src.Within(t, &n.inSecondary) {
			n.pane = i
		}
	}
	focus := src.FocusTag()
	can := func(t event.Tag) bool { return slices.Contains(n.order, t) }
	type listAt struct {
		tabstops.List
		at     image.Point
		h      int
		active image.Rectangle
	}
	// rowOf is the row of l that has t, and none for what the rows don't have
	rowOf := func(l *listAt, t event.Tag) (r image.Rectangle, ok bool) {
		if l.Tag == t || !slices.ContainsFunc(l.In, func(in event.Tag) bool { return src.Within(t, in) }) {
			return r, false
		}
		if l.At == nil {
			return r, true
		}
		full, _, ok := src.AreaBounds(t)
		mid := full.Min.Add(full.Max).Div(2).Sub(l.at)
		if r = l.At(mid); ok && mid.In(r) {
			return r.Add(l.at), true
		}
		// out of view it is a row's all the same, which the list has no place for
		return image.Rectangle{}, mid.Y < 0 || mid.Y >= l.h
	}
	var lists []*listAt
	for _, l := range tabstops.Lists() {
		if full, _, ok := src.AreaBounds(l.Tag); ok && !full.Empty() {
			la := &listAt{List: l, at: full.Min, h: full.Dy()}
			if focus == l.Tag {
				la.active = l.Row.Add(la.at)
			} else if focus != nil { // of no row, while the focus isn't in one
				la.active, _ = rowOf(la, focus)
			}
			lists = append(lists, la)
		}
	}
	var out []tabStop
	radios := tabstops.Radios(src, n.order, gtx.Dp(tabstops.RadioGap))
	rows := map[event.Tag]*listAt{} // the lists of what is an active row's
	var done []*tabstops.Bar
next:
	for _, t := range n.order {
		b := tabstops.BarOf(t)
		if b != nil {
			if slices.Contains(done, b) {
				continue
			}
			done = append(done, b)
			if t = b.Stop(can); t == nil {
				continue
			}
		}
		if _, text := t.(*richview.View); text || tabstops.Skipped(t) || tabstops.Passes(radios, t) {
			continue // what a press alone gives the focus to, or the arrows
		}
		full, shown, ok := src.AreaBounds(t)
		if !ok || full.Empty() {
			continue
		}
		for _, l := range lists {
			if r, ok := rowOf(l, t); ok {
				if r.Empty() || r != l.active {
					continue next
				}
				rows[t] = l
			}
		}
		at := onScreen(gtx, full, shown)
		s := tabStop{t, secOver}
		if n.over != nil {
			if !a.inOver(gtx, t, full) {
				continue
			}
		} else if a.covered(gtx, t, at) {
			continue
		} else {
			s.sec = a.sectionOf(gtx, t, at)
		}
		if b != nil && b.Before != nil {
			if i := slices.IndexFunc(out, func(o tabStop) bool { return o.tag == b.Before }); i >= 0 {
				out = slices.Insert(out, i, s)
				continue
			}
		}
		out = append(out, s)
	}
	// what is over a list and in no row (the days, drawn from the last one up) comes
	// before it, as it is read: from what is under it, the list is next
	for _, l := range lists {
		at := slices.IndexFunc(out, func(s tabStop) bool { return s.tag == l.Tag })
		if at < 0 {
			continue
		}
		var over []tabStop
		for i := at + 1; i < len(out); {
			t := out[i].tag
			if _, button := t.(*widget.Clickable); button && rows[t] == nil && tabstops.BarOf(t) == nil && src.Within(t, l.Tag) {
				over = append(over, out[i])
				out = slices.Delete(out, i, i+1)
				continue
			}
			i++
		}
		slices.SortStableFunc(over, func(x, y tabStop) int {
			a, _, _ := src.AreaBounds(x.tag)
			b, _, _ := src.AreaBounds(y.tag)
			return cmp.Compare(a.Min.Y, b.Min.Y)
		})
		out = slices.Insert(out, at, over...)
	}
	for _, l := range lists { // some have theirs drawn over the rows: first the list, then its row
		at := slices.IndexFunc(out, func(s tabStop) bool { return s.tag == l.Tag })
		row := slices.IndexFunc(out, func(s tabStop) bool { return rows[s.tag] == l })
		if row >= 0 && at > row {
			s := out[at]
			out = slices.Insert(slices.Delete(out, at, at+1), row, s)
		}
	}
	return out
}

// onScreen is shown, or for what is scrolled away the column it is in.
func onScreen(gtx layout.Context, full, shown image.Rectangle) image.Rectangle {
	if !shown.Empty() {
		return shown
	}
	y := gtx.Constraints.Max.Y / 2
	return image.Rect(full.Min.X, y, full.Max.X, y+1)
}

// navKeys takes Tab, the arrows of a bar and what F6 asked for. It runs once the
// window is laid out, for what nothing in it took.
func (a *App) navKeys(gtx layout.Context) {
	n := &a.nav
	focus := gtx.Source.FocusTag()
	if slackc.ModalOpen() || a.intro != nil || a.overlayOpen() {
		n.want, n.seen, n.rounds = 0, nil, 0 // what it has isn't kept: it goes with it
		if !slackc.ModalOpen() && a.intro == nil {
			a.radioKeys(gtx)
			a.tabOver(gtx)
		}
		return
	}
	defer func() { // nor is what the keys went through
		clear(n.order)
		n.order = n.order[:0]
	}()
	if focus == nil {
		n.seen = nil
	}
	bar := tabstops.BarOf(focus)
	if focus != nil && (focus != n.seen || bar != nil) {
		if full, shown, ok := gtx.Source.AreaBounds(focus); ok && !full.Empty() {
			n.seen, n.at = focus, a.sectionOf(gtx, focus, onScreen(gtx, full, shown))
			if n.last == nil {
				n.last = map[string]event.Tag{}
			}
			n.last[n.at] = focus
			if bar != nil {
				bar.Note(focus)
			}
		}
	}
	if by := n.want; by != 0 {
		n.want, n.rounds = 0, 0
		a.goToSection(gtx, by)
	}
	a.radioKeys(gtx)
	for bar != nil {
		ev, ok := gtx.Event(key.Filter{Focus: focus, Name: key.NameRightArrow}, key.Filter{Focus: focus, Name: key.NameDownArrow},
			key.Filter{Focus: focus, Name: key.NameLeftArrow}, key.Filter{Focus: focus, Name: key.NameUpArrow},
			key.Filter{Focus: focus, Name: key.NameHome}, key.Filter{Focus: focus, Name: key.NameEnd})
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		n.order = gtx.Source.AppendFocusOrder(n.order[:0])
		can := func(t event.Tag) bool { return slices.Contains(n.order, t) }
		to := focus
		switch e.Name {
		case key.NameRightArrow, key.NameDownArrow:
			to = bar.Step(focus, 1, can)
		case key.NameLeftArrow, key.NameUpArrow:
			to = bar.Step(focus, -1, can)
		default:
			to = bar.To(e.Name == key.NameEnd, can)
		}
		if to != nil && to != focus {
			a.giveFocus(gtx, to)
			focus = to
		}
	}
	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameTab, Optional: key.ModShift})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			a.tabInSection(gtx, e.Modifiers.Contain(key.ModShift))
		}
	}
}

// radioKeys are the arrows in a group of radio buttons, where nothing took them: the next
// one has the focus, and is chosen.
func (a *App) radioKeys(gtx layout.Context) {
	n := &a.nav
	for {
		focus := gtx.Source.FocusTag()
		if b, ok := gtx.Source.BoxIn(focus); !ok || b.Class != semantic.RadioButton {
			return
		}
		ev, ok := gtx.Event(key.Filter{Focus: focus, Name: key.NameRightArrow}, key.Filter{Focus: focus, Name: key.NameDownArrow},
			key.Filter{Focus: focus, Name: key.NameLeftArrow}, key.Filter{Focus: focus, Name: key.NameUpArrow})
		if !ok {
			return
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		by := 1
		if e.Name == key.NameLeftArrow || e.Name == key.NameUpArrow {
			by = -1
		}
		n.order = gtx.Source.AppendFocusOrder(n.order[:0])
		if c, ok := tabstops.Next(tabstops.Radios(gtx.Source, n.order, gtx.Dp(tabstops.RadioGap)), focus, by).(*widget.Clickable); ok && c != focus {
			c.Click()
			a.giveFocus(gtx, c)
		}
		clear(n.order)
		n.order = n.order[:0]
		return // the next one is from where the focus is then
	}
}

// tabOver is Tab in the topmost of what is open over the window, where that didn't take it
// itself. In one with nowhere to go, as a menu, whose rows are the arrows', the focus stays.
func (a *App) tabOver(gtx layout.Context) {
	n := &a.nav
	for i := len(a.overlays) - 1; i >= 0 && n.over == nil; i-- {
		if o := a.overlays[i]; !o.Dismissed() && !invisible(o) && !peeking(o) && !companion(o) && reflect.TypeOf(o).Comparable() {
			n.over = a.overlayLayers[o]
		}
	}
	if n.over == nil {
		return
	}
	at := n.at
	n.at = secOver
	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameTab, Optional: key.ModShift})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			a.tabInSection(gtx, e.Modifiers.Contain(key.ModShift))
		}
	}
	clear(n.order)
	n.order, n.over, n.at = n.order[:0], nil, at
}

// inOver reports whether t, drawn in at, is a stop of what has Tab to itself: not what
// closes it, which is all of the window around it, nor its card, which keeps the presses.
func (a *App) inOver(gtx layout.Context, t event.Tag, at image.Rectangle) bool {
	l := a.nav.over
	if !gtx.Source.Within(t, &l.area) {
		return false
	}
	if card := overlayRect(l.o); !card.Empty() && card.Inset(1).In(at) {
		return false
	}
	return !image.Rectangle{Max: gtx.Constraints.Max}.Inset(1).In(at)
}

// giveFocus has t take the focus, and come into view.
func (a *App) giveFocus(gtx layout.Context, t event.Tag) {
	gtx.Execute(key.FocusCmd{Tag: t})
	if !tabstops.ShowTail(func(in event.Tag) bool { return gtx.Source.Within(t, in) }) {
		gtx.Source.RevealFocus(image.Rectangle{Max: gtx.Constraints.Max})
	}
	a.Invalidate()
}

// tabInSection is Tab, or back is Shift+Tab: the next stop of the section, and
// the first after its last.
func (a *App) tabInSection(gtx layout.Context, back bool) {
	n := &a.nav
	stops := a.tabStops(gtx)
	sec := n.at
	in := func(s tabStop) bool { return s.sec == sec }
	if !slices.ContainsFunc(stops, in) {
		if sec = secPrimary; !slices.ContainsFunc(stops, in) {
			if len(stops) == 0 {
				return
			}
			sec = stops[0].sec
		}
	}
	stops = slices.DeleteFunc(stops, func(s tabStop) bool { return s.sec != sec })
	focus := gtx.Source.FocusTag()
	by := 1
	if back {
		by, n.rounds = -1, 0
	}
	i := slices.IndexFunc(stops, func(s tabStop) bool { return s.tag == focus })
	if i < 0 {
		// it isn't a stop (a row's button the arrows left, a text): what is drawn
		// next to it is
		if i = a.stopBy(stops, focus, back); i < 0 {
			i = 0
			if back {
				i = len(stops) - 1
			}
		}
	} else {
		i += by
		switch {
		case i >= len(stops):
			i = 0
			a.wentRound()
		case i < 0:
			i = len(stops) - 1
		}
	}
	a.giveFocus(gtx, stops[i].tag)
}

// stopBy is the stop drawn after what has the focus, or back the one before it; -1:
// there is none.
func (a *App) stopBy(stops []tabStop, focus event.Tag, back bool) int {
	order := a.nav.order
	at := slices.Index(order, focus)
	if at < 0 {
		return -1
	}
	best := -1
	for i, s := range stops {
		switch p := slices.Index(order, s.tag); {
		case !back && p > at && (best < 0 || p < slices.Index(order, stops[best].tag)):
			best = i
		case back && p < at && (best < 0 || p > slices.Index(order, stops[best].tag)):
			best = i
		}
	}
	return best
}

// goToSection gives the focus to the next section, or the previous one.
func (a *App) goToSection(gtx layout.Context, by int) {
	n := &a.nav
	stops := a.tabStops(gtx)
	has := func(sec string) bool {
		return slices.ContainsFunc(stops, func(s tabStop) bool { return s.sec == sec })
	}
	at := slices.Index(sectionOrder, n.at)
	if at < 0 && by < 0 {
		at = 0
	}
	for range sectionOrder {
		at = (at + by + len(sectionOrder)) % len(sectionOrder)
		if sec := sectionOrder[at]; has(sec) {
			if t := a.sectionStart(gtx, stops, sec); t != nil {
				n.at = sec
				a.giveFocus(gtx, t)
			}
			return
		}
	}
}

// sectionStart is where sec takes the focus.
func (a *App) sectionStart(gtx layout.Context, stops []tabStop, sec string) event.Tag {
	if t := a.nav.last[sec]; t != nil && slices.Contains(a.nav.order, t) {
		if full, shown, ok := gtx.Source.AreaBounds(t); ok && !shown.Empty() && a.sectionOf(gtx, t, shown) == sec && !full.Empty() && !a.covered(gtx, t, shown) {
			return t
		}
	}
	var first event.Tag
	for _, s := range stops {
		if s.sec != sec {
			continue
		}
		if first == nil || sec == secSidebar && slices.ContainsFunc(tabstops.Lists(), func(l tabstops.List) bool { return l.Tag == s.tag }) {
			first = s.tag
		}
		switch s.tag.(type) {
		case *composer.Editor, *sbKbTag:
			return s.tag
		}
	}
	return first
}

// wentRound counts a Tab that came back to the section's first stop.
func (a *App) wentRound() {
	n := &a.nav
	if n.told || n.over != nil {
		return
	}
	if n.rounds++; n.rounds < tabRoundsToHelp && !a.sectionHelpDue() {
		return
	}
	n.rounds, n.told = 0, true
	a.openSectionHelp()
}

// sectionHelpPref has the dialog come at the first round; seeing it clears it.
const sectionHelpPref = "should_show_contextual_help_for_section_navigation"

func (a *App) sectionHelpDue() bool {
	c := a.Core()
	return c != nil && c.PrefBool(sectionHelpPref, false)
}

func (a *App) openSectionHelp() {
	if c := a.Core(); c != nil && c.PrefBool(sectionHelpPref, false) {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := c.SetPref(ctx, sectionHelpPref, false); err != nil {
				log.Printf("sections: %v", err)
			}
		}()
	}
	a.ShowOverlay(popups.NewSectionHelp(a))
}
