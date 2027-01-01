package ui

import (
	"image"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/i18n"
)

// rowAt is a point of the sidebar's row with item key, f of the way down it.
func (e *perfEnv) rowAt(t *testing.T, itemKey string, f float32) image.Point {
	t.Helper()
	s := &e.a.sidebar
	p := s.sbPos(itemKey)
	if p < 0 {
		t.Fatalf("no row %q in the sidebar", itemKey)
	}
	top, next := s.kb.rowOff[p], s.kb.rowOff[p+1]
	return s.origin.Add(image.Pt(60, s.listTop-s.scrollTop()+top+int(float32(next-top)*f)))
}

func (e *perfEnv) pointerAt(kind pointer.Kind, p image.Point, held bool) {
	ev := pointer.Event{Kind: kind, Source: pointer.Mouse, Position: e.surface(f32.Pt(float32(p.X), float32(p.Y)))}
	if held {
		ev.Buttons = pointer.ButtonPrimary
	}
	e.r.Queue(ev)
	e.frame()
}

// hold presses at from and moves to to, a step at a time, without letting go.
func (e *perfEnv) hold(from, to image.Point) {
	e.pointerAt(pointer.Move, from, false)
	e.pointerAt(pointer.Press, from, true)
	for i := 1; i <= 8; i++ {
		d := to.Sub(from)
		e.pointerAt(pointer.Move, from.Add(image.Pt(d.X*i/8, d.Y*i/8)), true)
	}
}

func (e *perfEnv) letGo(at image.Point) {
	e.pointerAt(pointer.Release, at, false)
	e.frame()
}

func (e *perfEnv) sectionOrder() (out []string) {
	for _, s := range e.a.model().Sections {
		out = append(out, s.ID)
	}
	return out
}

// A conversation dragged onto a section goes there, a heading to another
// place, and what a section doesn't take changes nothing.
func TestTackSidebarDrag(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1200, 900), 1)
	e.settle(300 * time.Millisecond)
	a := e.a
	shots := os.Getenv("TACK_DRAG_SHOTS")
	var own, team *sbSection
	for i := range a.model().Sections {
		switch s := &a.model().Sections[i]; {
		case s.Type == "standard" && s.Fixed && team == nil:
			team = s
		case custom(s) && own == nil:
			own = s
		}
	}
	if team == nil || own == nil {
		t.Fatalf("sections: %+v, ids %v", a.model().Sections, ids)
	}
	ownID, teamID := own.ID, team.ID
	dm := ""
	for _, id := range sectionOfType(a, "direct_messages").Rows {
		if cv := a.model().conv(id); cv.Kind == "im" && a.Core().SectionTakes(ownID, "standard", id) {
			dm = id
			break
		}
	}
	if dm == "" {
		t.Fatal("no direct message to move")
	}
	route := a.router.Current()
	in := func(sec, ch string) bool { s := a.sectionByID(sec); return s != nil && secHas(s, ch) }

	// onto a team's: every section that doesn't take it is faded, and nothing moves
	to := e.rowAt(t, "sectionHeading-"+teamID, .5)
	e.hold(e.rowAt(t, dm, .5), to)
	d := &a.sidebar.drag
	if !d.dragging || d.target != teamID || d.takes[teamID] || !d.takes[ownID] {
		t.Fatalf("over a team: %+v", *d)
	}
	e.shotTo(t, shots, "over-a-team")
	e.letGo(to)
	e.settle(300 * time.Millisecond)
	if in(teamID, dm) || d.dragging || a.router.Current() != route {
		t.Errorf("dropped on a team: there %v, route %v", in(teamID, dm), a.router.Current())
	}

	// Escape lets go of it
	to = e.rowAt(t, "sectionHeading-"+ownID, .5)
	e.hold(e.rowAt(t, dm, .5), to)
	if !a.sidebar.sbDropsIn(ownID) {
		t.Fatalf("over the viewer's: %+v", *d)
	}
	e.shotTo(t, shots, "over-the-viewers")
	e.press(key.NameEscape, 0)
	if d.dragging {
		t.Fatal("Escape didn't end it")
	}
	e.letGo(to)
	e.settle(300 * time.Millisecond)
	if in(ownID, dm) {
		t.Error("moved after Escape")
	}

	// onto the viewer's
	e.hold(e.rowAt(t, dm, .5), to)
	e.letGo(to)
	e.until("the conversation in the section", 10*time.Second, func() bool { return in(ownID, dm) })
	if in(sectionOfType(a, "direct_messages").ID, dm) || a.router.Current() != route {
		t.Errorf("moved: still in direct messages, or opened (%v)", a.router.Current())
	}
	e.until("the toast", 5*time.Second, func() bool { return a.toast.undo != nil })
	// and back where it belongs
	to = e.rowAt(t, "sectionHeading-"+sectionOfType(a, "direct_messages").ID, .5)
	e.hold(e.rowAt(t, dm, .5), to)
	e.letGo(to)
	e.until("the conversation back", 10*time.Second, func() bool { return !in(ownID, dm) && in(sectionOfType(a, "direct_messages").ID, dm) })

	// a heading: over the other's first half it goes before it, over its second after
	was := e.sectionOrder()
	from, first := slices.Index(was, teamID), "sectionHeading-"+was[0]
	drag := func(f float32) {
		t.Helper()
		to := e.rowAt(t, first, f)
		e.hold(e.rowAt(t, "sectionHeading-"+teamID, .5), to)
		if !d.dragging || d.target != was[0] || !d.heading || d.after != (f > 1) {
			t.Fatalf("a heading over the first, %v of its heading down: %+v", f, *d)
		}
		e.shotTo(t, shots, map[bool]string{false: "a-heading-before", true: "a-heading-after"}[d.after])
		e.letGo(to)
	}
	drag(.2)
	want := slices.Insert(slices.Delete(slices.Clone(was), from, from+1), 0, teamID)
	e.until("the section first", 10*time.Second, func() bool { return slices.Equal(e.sectionOrder(), want) })
	if a.sbCollapsed(&sbRow{kind: sbHeading, key: teamID}) {
		t.Error("the drop collapsed it")
	}
	drag(1.5)
	want[0], want[1] = want[1], want[0]
	e.until("the section second", 10*time.Second, func() bool { return slices.Equal(e.sectionOrder(), want) })

	// let go of outside the list, it stays
	e.hold(e.rowAt(t, "sectionHeading-"+teamID, .5), image.Pt(700, 300))
	e.letGo(image.Pt(700, 300))
	e.settle(300 * time.Millisecond)
	if !slices.Equal(e.sectionOrder(), want) || d.dragging {
		t.Errorf("dropped outside: %v, want %v", e.sectionOrder(), want)
	}

	// a click is still a click
	e.click(e.rowAt(t, dm, .5))
	e.settle(300 * time.Millisecond)
	if a.router.Current().Channel() != dm {
		t.Errorf("a click opened %v", a.router.Current())
	}
}

// What stands for a team isn't the viewer's to rename, delete or fill.
func TestTackTeamSectionMenu(t *testing.T) {
	e, _, _ := tackWindow(t, i18n.EnUS, image.Pt(1200, 900), 1)
	e.settle(300 * time.Millisecond)
	a := e.a
	labels := func(l []MenuItem) string {
		var out []string
		for _, it := range l {
			out = append(out, it.Label)
			for _, sub := range it.Sub {
				out = append(out, sub.Label)
			}
		}
		return strings.Join(out, "\n")
	}
	channel := ""
	for i := range a.model().Sections {
		s := &a.model().Sections[i]
		if s.Type != "standard" && s.Type != "stars" {
			continue
		}
		for _, menu := range []string{labels(a.sectionMenuItems(s)), labels(a.sectionContextItems(s))} {
			for what, want := range map[string]bool{"Rename": custom(s), "Delete section": custom(s), "Manage conversations": custom(s) || s.Type == "stars", "Create a new section": true} {
				if got := strings.Contains(menu, what); got != want {
					t.Errorf("%s (fixed %v): %q offered: %v", s.Name, s.Fixed, what, got)
				}
			}
		}
		if s.Fixed && channel == "" && len(s.Rows) > 0 {
			channel = s.Rows[0]
		}
	}
	if channel == "" {
		t.Fatal("no team's channel")
	}
	menu := labels(a.moveToMenuItems([]string{channel}, moveMenuOpts{}))
	for i := range a.model().Sections {
		if s := &a.model().Sections[i]; s.Fixed && strings.Contains(menu, s.Name) {
			t.Errorf("%q is offered to move to:\n%s", s.Name, menu)
		}
	}
	if icon, _ := headerStarIcon(a.channelSections(channel)); icon != "star" {
		t.Errorf("a team's channel has %q in its header, not the star", icon)
	}
}

// In organize mode a pick takes the others along, and the list scrolls under a
// drag near its end.
func TestTackSidebarDragPicks(t *testing.T) {
	e, _, _ := tackWindow(t, "pt-BR", image.Pt(1200, 760), 1)
	e.settle(300 * time.Millisecond)
	e.setDark(true)
	a := e.a
	shots := os.Getenv("TACK_DRAG_SHOTS")
	own := ""
	for i := range a.model().Sections {
		if s := &a.model().Sections[i]; custom(s) {
			own = s.ID
		}
	}
	dms := sectionOfType(a, "direct_messages")
	var picks []string
	for _, id := range dms.Rows {
		if len(picks) < 2 && a.Core().SectionTakes(own, "standard", id) {
			picks = append(picks, id)
		}
	}
	a.sbEnterEditMode("")
	e.settle(200 * time.Millisecond)
	for _, id := range picks {
		a.sidebar.edit.setPicked(id, true)
	}
	e.frame()
	to := e.rowAt(t, "sectionHeading-"+own, .5)
	e.hold(e.rowAt(t, picks[1], .5), to)
	if d := &a.sidebar.drag; !slices.Equal(d.ids, picks) || d.target != own {
		t.Fatalf("dragging %v over %s, want %v over %s", d.ids, d.target, picks, own)
	}
	if drawn := e.drawnFrame(); !slices.Contains(drawn, i18n.NS("channel_sidebar").T("{count, plural, =1 {# selected} other {# selected}}", "count", 2)) {
		t.Errorf("no count under the pointer: %q", drawn)
	}
	e.shotTo(t, shots, "picks")
	e.letGo(to)
	e.until("both in the section", 10*time.Second, func() bool {
		s := a.sectionByID(own)
		return secHas(s, picks[0]) && secHas(s, picks[1])
	})
	a.sbExitEditMode()
	e.settle(200 * time.Millisecond)

	s := &a.sidebar
	if s.scrollTop() != 0 {
		t.Fatalf("scrolled to %d to begin with", s.scrollTop())
	}
	end := s.origin.Add(image.Pt(60, s.listTop+s.kb.listH-3))
	e.hold(e.rowAt(t, picks[0], .5), end)
	e.until("the list at its end", 10*time.Second, func() bool { return s.scrollTop() == s.kb.rowOff[len(s.kb.rowOff)-1]-s.kb.listH })
	top := s.origin.Add(image.Pt(60, s.listTop+3))
	e.pointerAt(pointer.Move, top, true)
	e.until("the list at its top", 10*time.Second, func() bool { return s.scrollTop() == 0 })
	e.letGo(s.origin.Add(image.Pt(60, 20))) // over the workspace's name: nowhere
	e.settle(200 * time.Millisecond)
	if !secHas(a.sectionByID(own), picks[0]) {
		t.Error("let go of over the header, it moved")
	}
}

// Favorites with nothing in them say what goes there, and take it.
func TestTackEmptyFavorites(t *testing.T) {
	e, _, _ := tackWindow(t, "pt-BR", image.Pt(1200, 900), 1)
	e.settle(300 * time.Millisecond)
	a := e.a
	stars := sectionOfType(a, "stars")
	id, was := stars.ID, append([]string(nil), stars.Rows...)
	a.moveMany(was, nil, []core.SectionItems{{Section: id, Channels: was}}, nil)
	e.until("no favorites", 10*time.Second, func() bool { s := a.sectionByID(id); return s != nil && len(s.Rows) == 0 && s.StarredBanner })
	a.sidebar.starClicked = true // the heading's "New" holds it closed until it is clicked
	if a.sidebar.collapsed[id] {
		a.sbSetCollapsed(&sbRow{kind: sbHeading, key: id}, false)
	}
	e.until("the banner", 5*time.Second, func() bool { return a.sidebar.sbPos(sbStarredBannerKey) >= 0 })
	dm := sectionOfType(a, "direct_messages").Rows[0]
	to := e.rowAt(t, sbStarredBannerKey, .5)
	e.hold(e.rowAt(t, dm, .5), to)
	e.shotTo(t, os.Getenv("TACK_DRAG_SHOTS"), "empty-favorites")
	e.letGo(to)
	e.until("a favorite", 10*time.Second, func() bool { return secHas(a.sectionByID(id), dm) })
	if a.sectionByID(id).StarredBanner {
		t.Error("the banner stayed")
	}
}
