package huddleui

import (
	"context"
	"errors"
	"image"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/op"

	"github.com/some-du6e/clack/internal/huddle"
)

type doorLine struct {
	handLine
	mu           sync.Mutex
	mute, remove bool
	did          []string
	refuse       string
	hold         chan struct{}
	away         func(user string) // takes them off the list, as the real one does
}

func (l *doorLine) Doors() (bool, bool) { return l.mute, l.remove }
func (l *doorLine) note(what, user string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.did = append(l.did, what+" "+user)
	if l.refuse == user {
		return errors.New("no")
	}
	return nil
}
func (l *doorLine) Admit(_ context.Context, u string) error {
	if l.hold != nil {
		<-l.hold
	}
	return l.note("admit", u)
}
func (l *doorLine) Remove(_ context.Context, u string) error {
	if l.away != nil {
		l.away(u)
	}
	return l.note("remove", u)
}
func (l *doorLine) Mute(_ context.Context, u string) error { return l.note("mute", u) }
func (l *doorLine) done() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.did)
}

// doorEnv is the window in a call of another service, with a pointer.
type doorEnv struct {
	*shotEnv
	s   *huddle.Session
	l   *doorLine
	leg *huddle.Leg
	r   input.Router
	ops op.Ops
	sz  image.Point
	at  time.Duration
}

func newDoorEnv(t *testing.T) *doorEnv {
	se, _ := windowShotEnv(t, false, 2)
	se.w.tweak = nil
	e := &doorEnv{shotEnv: se, sz: image.Pt(589, 351), l: &doorLine{handLine: handLine{up: make(chan *huddle.Leg, 1)}, mute: true, remove: true}}
	s, err := huddle.Join(context.Background(), huddle.Options{Client: lineRoom{}, SelfID: huddle.FakeSelfUser, Logf: t.Logf, OnChange: e.c.onSession,
		Device: huddle.NewToneDevice(440), Line: func(string) huddle.Line { return e.l }}, hcChannel)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Leave)
	e.leg, e.s = <-e.l.up, s
	e.leg.People([]huddle.LinePerson{{User: huddle.FakeRemoteUser}})
	e.c.mu.Lock()
	e.c.s, e.c.win = s, e.w
	e.c.mu.Unlock()
	return e
}

func (e *doorEnv) draw() {
	for range 2 {
		e.ops.Reset()
		gtx := shotCtx(&e.ops, e.sz.X, e.sz.Y)
		gtx.Source = e.r.Source()
		e.w.layout(gtx)
		e.r.Frame(&e.ops)
	}
}

func (e *doorEnv) move(p image.Point) {
	e.at += time.Second
	e.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(float32(p.X), float32(p.Y)), Time: e.at})
	e.draw()
}

func (e *doorEnv) strings() string {
	return strings.Join(hudStrings(hudSurface{w: e.sz.X, h: e.sz.Y, draw: func(gtx C) { e.w.layout(gtx) }}), "\n")
}

// Who asks to come in is said over the huddle and on the docked bar, and let in or
// turned away in the panel, one by one or all at once.
func TestPeopleAskToComeIn(t *testing.T) {
	e := newDoorEnv(t)
	e.draw()
	if got := e.strings(); strings.Contains(got, "requesting") {
		t.Fatalf("nobody asks: %q", got)
	}
	e.leg.Knocking([]string{"U0THIRD001"})
	render(t, "knock-banner", 589, 351, func(gtx C) { e.w.layout(gtx) })
	for _, want := range []string{"Third Person", "is requesting access to this huddle.", "View request"} {
		if !strings.Contains(e.strings(), want) {
			t.Errorf("the banner lacks %q: %q", want, e.strings())
		}
	}
	e.w.click("knocks-close").Click()
	e.draw()
	if strings.Contains(e.strings(), "requesting") {
		t.Error("closed, and it is still there")
	}
	e.leg.Knocking([]string{"U0THIRD001", "U0FOURTH01"})
	e.draw()
	if !strings.Contains(e.strings(), "are requesting access to this huddle.") {
		t.Errorf("somebody else asks: %q", e.strings())
	}
	e.w.click("knocks-view").Click()
	e.draw()
	if e.w.people == nil {
		t.Fatal("no panel")
	}
	render(t, "knock-requests", 589, 351, func(gtx C) { e.w.layout(gtx) })
	got := e.strings()
	for _, want := range []string{"Requests  2", "People  2", "Decline", "Accept", "Accept All Requests"} {
		if !strings.Contains(got, want) {
			t.Errorf("the panel lacks %q: %q", want, got)
		}
	}
	if strings.Contains(got, "expire") || strings.Contains(got, "thread") {
		t.Errorf("Slack's rules in another service's call: %q", got)
	}

	// where the call lets nobody be sent away, only Accept is there
	e.l.remove = false
	if strings.Contains(e.strings(), "Decline") {
		t.Error("offers to turn away, and can't")
	}
	e.l.remove = true

	// turned away: off the list at once
	e.l.away = func(u string) {
		e.leg.Knocking(slices.DeleteFunc(e.s.State().Knocking, func(k string) bool { return k == u }))
	}
	e.w.click("people:0:U0FOURTH01::no").Click()
	e.draw()
	waitFor(t, "turned away", func() bool { return slices.Equal(e.l.done(), []string{"remove U0FOURTH01"}) })
	if k := e.s.State().Knocking; !slices.Equal(k, []string{"U0THIRD001"}) {
		t.Errorf("still asking: %v", k)
	}

	// let in, and the button waits for the call
	e.l.hold = make(chan struct{})
	e.w.click("people:0:U0THIRD001::yes").Click()
	e.draw()
	e.w.click("people:0:U0THIRD001::yes").Click()
	e.draw()
	if !e.w.letIn["U0THIRD001"] {
		t.Error("the button doesn't wait")
	}
	close(e.l.hold)
	waitFor(t, "let in", func() bool { e.draw(); return !e.w.letIn["U0THIRD001"] })
	if got := e.l.done(); !slices.Equal(got[1:], []string{"admit U0THIRD001"}) {
		t.Errorf("asked twice: %v", got)
	}
	e.leg.Knocking(nil)
	e.draw()
	if e.w.people != nil {
		t.Error("nobody asks any more, and the panel stays")
	}

	// all of them, one of whom had left
	e.l.mu.Lock()
	e.l.did, e.l.refuse = nil, "U0FOURTH01"
	e.l.mu.Unlock()
	e.leg.Knocking([]string{"U0THIRD001", "U0FOURTH01"})
	e.w.openPeople(e.s)
	e.draw()
	e.w.people.all.Click()
	e.draw()
	waitFor(t, "what became of it", func() bool { e.draw(); return e.w.notice != "" })
	if got := e.w.notice; got != "Couldn’t let Fourth Person into the huddle. They may have left." {
		t.Errorf("notice %q", got)
	}
	if got := e.l.done(); len(got) != 2 {
		t.Errorf("%v", got)
	}

	// the docked bar
	for _, w := range []int{1000, 1400} {
		render(t, "knock-dock-"+itoa(w), w, 68, func(gtx C) { e.c.LayoutDock(gtx, e.w.th) })
		strs := strings.Join(hudStrings(hudSurface{w: w, h: 68, draw: func(gtx C) { e.c.LayoutDock(gtx, e.w.th) }}), "\n")
		if wide := strings.Contains(strs, "2 people are requesting to join"); wide != (w > 1220) {
			t.Errorf("%d: %q", w, strs)
		}
	}
	e.w.people = nil
	e.c.dock.click("knocks").Click()
	render(t, "knock-dock", 1400, 68, func(gtx C) { e.c.LayoutDock(gtx, e.w.th) })
	e.draw()
	if e.w.people == nil {
		t.Error("the bar's button opened nothing")
	}
}

// A person's tile has their menu, and what the call lets the viewer do is in it.
func TestTileMenu(t *testing.T) {
	e := newDoorEnv(t)
	e.leg.People([]huddle.LinePerson{{User: huddle.FakeRemoteUser}, {User: "U0THIRD001", Muted: true}})
	e.draw()
	st := e.s.State()
	labels := func(i int) (out []string) {
		for _, it := range e.w.tileMenu(e.s, e.s.State(), e.s.State().Participants[i]) {
			if it.Disabled {
				it.Label += " (off)"
			}
			out = append(out, it.Label)
		}
		return out
	}
	if got, want := labels(0), []string{"Mute microphone", "Hide self-view"}; !slices.Equal(got, want) {
		t.Errorf("your own: %q", got)
	}
	if got, want := labels(1), []string{"View profile", "Mute microphone", "Pin participant", "Remove from huddle"}; !slices.Equal(got, want) {
		t.Errorf("somebody's: %q", got)
	}
	if got := labels(2)[1]; got != "Mute microphone (off)" {
		t.Errorf("who is muted: %q", got)
	}
	e.l.mute, e.l.remove = false, false
	if got, want := labels(1), []string{"View profile", "Pin participant"}; !slices.Equal(got, want) {
		t.Errorf("a call that lets the viewer do neither: %q", got)
	}
	e.l.mute, e.l.remove = true, true

	// the button is there under the pointer, and stays while it is on it
	g := compactTiles(shotCtx(&e.ops, 589, 351), galleryRect(e), 3)
	r := g.tiles[1]
	e.move(r.Min.Add(r.Size().Div(2)))
	key := "tile:" + st.Participants[1].UserID + "/" + st.Participants[1].AttendeeID
	if !e.w.click(key).Hovered() {
		t.Fatal("the tile isn't under the pointer")
	}
	b := e.w.personBtn.Min.Add(e.w.personBtn.Size().Div(2))
	if b.X < r.Min.X+r.Dx()/2 || b.Y > r.Min.Y+r.Dy()/2 {
		t.Fatalf("the button is at %v, in %v", b, r)
	}
	e.move(b)
	if !e.w.click(key+":menu").Hovered() || e.w.personBtn.Empty() {
		t.Fatal("the button went from under the pointer")
	}
	e.r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(float32(b.X), float32(b.Y)), Time: e.at},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(float32(b.X), float32(b.Y)), Time: e.at})
	e.draw()
	if e.w.person == nil {
		t.Fatal("no menu")
	}
	render(t, "tile-menu", 589, 351, func(gtx C) { e.w.layout(gtx) })

	for _, it := range e.w.person.Items() {
		if it.Key == "mute" || it.Key == "remove" {
			it.Do()
		}
	}
	waitFor(t, "both asked", func() bool { return len(e.l.done()) == 2 })
	waitFor(t, "said", func() bool { e.draw(); return e.w.notice == "Remote Example was removed from the huddle." })

	// what the call refuses is said
	e.l.mu.Lock()
	e.l.refuse = huddle.FakeRemoteUser
	e.l.mu.Unlock()
	e.c.mutePerson(e.s, e.s.State().Participants[1])
	waitFor(t, "refused", func() bool { e.draw(); return e.w.notice == "Couldn’t mute Remote Example. Try again." })

	// your own, opened before somebody muted you, doesn't turn it on
	mine := e.w.tileMenu(e.s, e.s.State(), e.s.State().Participants[0])[0]
	e.s.SetMuted(true)
	mine.Do()
	if !e.s.State().Muted {
		t.Error("Mute microphone turned it on")
	}

	// the menu goes with its person
	e.w.closeMenus()
	e.w.togglePerson(e.s, e.s.State(), e.s.State().Participants[1], key, e.w.personBtn)
	e.draw()
	if e.w.person == nil {
		t.Fatal("the menu didn't open")
	}
	e.leg.People([]huddle.LinePerson{{User: "U0THIRD001"}})
	e.draw()
	if e.w.person != nil {
		t.Error("they left, and their menu stays")
	}
}

// galleryRect is where the window puts the tiles with nobody's camera on.
func galleryRect(e *doorEnv) image.Rectangle {
	gtx := shotCtx(&e.ops, e.sz.X, e.sz.Y)
	sz := gtx.Constraints.Max
	r := image.Rect(0, gtx.Dp(winTitleH), sz.X, sz.Y-gtx.Dp(winFooterH))
	r.Min.Y += gtx.Dp(4) + gtx.Dp(16) + gtx.Dp(connBtnH)
	if ph := gtx.Dp(winPaneMaxH); r.Dy() > ph {
		r.Min.Y += (r.Dy() - ph) / 2
		r.Max.Y = r.Min.Y + ph
	}
	return r
}

// Pinned people come first, take the stage once there is a camera, and say so.
func TestPinParticipant(t *testing.T) {
	e, s := windowShotEnv(t, false, 4)
	room := s.State().RoomID
	e.c.pin(room, "U0FOURTH01", true)
	ps := []huddle.Participant{{UserID: huddle.FakeSelfUser, Self: true}, {UserID: "U0THIRD001"}, {UserID: "U0FOURTH01"}}
	got, n := e.c.pinnedFirst(room, ps)
	if n != 1 || got[0].UserID != "U0FOURTH01" || !got[1].Self || ps[0].UserID != huddle.FakeSelfUser {
		t.Errorf("%d %+v", n, got)
	}
	if _, n := e.c.pinnedFirst("another", ps); n != 0 {
		t.Error("pinned in another huddle")
	}
	render(t, "pin-audio", 589, 351, func(gtx C) { e.w.layout(gtx) })
	tweak := e.w.tweak
	e.w.tweak = func(st *huddle.State) {
		tweak(st)
		st.Videos = []huddle.Video{{Key: "v1", AttendeeID: "att-third", UserID: "U0THIRD001", W: 640, H: 360}}
	}
	render(t, "pin-video", 900, 560, func(gtx C) { e.w.layout(gtx) })
	e.c.pin(room, "U0THIRD001", true)
	render(t, "pin-two", 900, 560, func(gtx C) { e.w.layout(gtx) })
	e.w.click("tile:U0FOURTH01/att-fourth:pin").Click()
	render(t, "pin-off", 900, 560, func(gtx C) { e.w.layout(gtx) })
	if e.c.isPinned(room, "U0FOURTH01") || !e.c.isPinned(room, "U0THIRD001") {
		t.Error("the pill unpins its own")
	}
}

// Escape closes what opened last in the huddle's window.
func TestEscapeClosesPanels(t *testing.T) {
	e := newDoorEnv(t)
	r := new(input.Router)
	var ops op.Ops
	frame := func() {
		ops.Reset()
		gtx := shotCtx(&ops, 589, 351)
		gtx.Source = r.Source()
		e.w.layout(gtx)
		r.Frame(&ops)
	}
	for _, c := range []struct {
		name string
		open func()
		is   func() bool
	}{
		{"the people", func() { e.w.openPeople(e.s) }, func() bool { return e.w.people != nil }},
		{"the stickers", e.w.toggleStickers, func() bool { return e.w.stick != nil }},
	} {
		frame()
		c.open()
		frame()
		frame()
		if !c.is() {
			t.Fatalf("%s: not open", c.name)
		}
		r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
		frame()
		frame()
		if c.is() {
			t.Errorf("%s: open after Escape", c.name)
		}
	}
}
