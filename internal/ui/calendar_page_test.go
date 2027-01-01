package ui

import (
	"encoding/json"
	"fmt"
	"image"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/gpu/headless"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"

	"github.com/some-du6e/clack/internal/agenda"
	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/imgcache"
	"github.com/some-du6e/clack/internal/store"
	"github.com/some-du6e/clack/internal/teams"
	"github.com/some-du6e/clack/internal/ui/popups"
	"github.com/some-du6e/clack/internal/ui/theme"
	"github.com/some-du6e/clack/internal/ui/views"
)

// made is a new meeting the page asked for.
type made struct {
	at     time.Time
	length time.Duration
}

type writableAgenda struct {
	agenda.Source
	made chan made
	did  chan string
	told func(string)
}

func (*writableAgenda) Writes() bool { return true }
func (a *writableAgenda) New(token string, at time.Time, length time.Duration) {
	a.made <- made{at, length}
}
func (a *writableAgenda) Huddle(_, title string, guests []string) {
	a.did <- "huddle " + title + " " + strings.Join(guests, " ")
}
func (a *writableAgenda) Move(_, id string, at time.Time, length time.Duration) {
	if at.IsZero() {
		a.did <- "move"
		return
	}
	a.did <- "move " + at.Format("Mon 15:04") + " " + length.String()
}
func (a *writableAgenda) Cancel(_, id string)           { a.did <- "cancel" }
func (a *writableAgenda) Answer(_, answer string) error { a.did <- answer; return nil }
func (a *writableAgenda) OnChange(f func(string))       { a.told = f }

// calendarEnv is the window over the made-up company, with its calendar. With
// CALENDAR_SHOTS_DIR it draws, and shot keeps what it drew.
func calendarEnv(t *testing.T, not bool) (*perfEnv, *writableAgenda, func(string)) {
	t.Helper()
	dir := os.Getenv("CALENDAR_SHOTS_DIR")
	b := teams.New(teams.Fixture(time.Now()), func(string, string, any) {})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Serve(ln); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	s, home := b.Session(), t.TempDir()
	s.World.SetPrefs(map[string]any{"locale": "pt-BR"})
	i18n.SetLocale("pt-BR", nil)
	t.Cleanup(func() { i18n.SetLocale(i18n.EnUS, nil) })
	if err := os.WriteFile(filepath.Join(home, "ui.json"), []byte(`{"realtime":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// a Monday morning, whenever this runs: the page opens at the hour it is
	now := time.Date(2026, 12, 28, 9, 48, 0, 0, time.Local)
	views.CalendarNow = func() time.Time { return now }
	t.Cleanup(func() { views.CalendarNow = time.Now })
	src := &writableAgenda{Source: b.MadeUpAgenda(now), made: make(chan made, 9), did: make(chan string, 9)}
	e := &perfEnv{tb: t, fs: s.FS, home: home, size: image.Pt(2560, 1600), scale: 2, now: time.Now(), start: time.Now()}
	images := imgcache.New(s.Fetch, "", nil)
	e.a = New(Options{ConfigDir: home, Started: e.start, Agenda: src}, images)
	c, err := s.NewClient()
	if err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(home, "cache")
	svc := core.New(c, store.New(cache))
	svc.NotSlack = !not
	e.a.Attach(svc, cache)
	images.SetInvalidate(func() {})
	e.a.th.Images = images
	if installHooks != nil {
		installHooks(e.a)
	}
	e.a.data.start(e.a)
	if dir != "" {
		if e.gpu, err = headless.NewWindow(e.size.X, e.size.Y); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(e.shutdown)
	e.waitReady()
	return e, src, func(name string) {
		if dir != "" {
			e.settle(500 * time.Millisecond)
			e.shotTo(t, dir, name)
		}
	}
}

func TestCalendarPage(t *testing.T) {
	e, src, shot := calendarEnv(t, false)
	e.a.railRects = map[string]image.Rectangle{}
	e.until("the calendar's tab", 10*time.Second, func() bool { return !e.a.railRects["calendar"].Empty() })
	r := e.a.railRects["calendar"]
	e.click(r.Min.Add(r.Size().Div(2)))
	e.until("the page", 5*time.Second, func() bool { return e.a.activeRail() == "calendar" })
	e.settle(300 * time.Millisecond)
	shot("work-week")

	// a click over a free hour asks for half an hour there
	e.click(image.Pt(700, 1100))
	e.settle(200 * time.Millisecond)
	select {
	case m := <-src.made:
		if m.length != 30*time.Minute || m.at.Minute()%30 != 0 || m.at.Weekday() != time.Monday {
			t.Errorf("asked for %v from %v", m.length, m.at)
		}
	default:
		t.Error("the click asked for nothing")
	}
	// a drag, for what it covers
	drags := 0
	drag := func(from, to image.Point) {
		at := func(p image.Point) f32.Point { return e.surface(f32.Pt(float32(p.X), float32(p.Y))) }
		e.r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at(from)})
		e.settle(50 * time.Millisecond)
		e.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at(to)})
		e.settle(50 * time.Millisecond)
		drags++
		shot(fmt.Sprintf("drag-%d", drags))
		e.r.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at(to)})
		e.settle(200 * time.Millisecond)
	}
	drag(image.Pt(700, 1100), image.Pt(700, 1100+3*48)) // 48 dp an hour, 2 px a dp
	select {
	case m := <-src.made:
		if m.length < 90*time.Minute || m.length > 105*time.Minute || m.at.Minute()%15 != 0 {
			t.Errorf("dragged for %v from %v", m.length, m.at)
		}
	default:
		t.Error("the drag asked for nothing")
	}
	select {
	case m := <-src.made:
		t.Errorf("asked twice: %v", m)
	default:
	}

	// the viewer's own meeting is taken to another day and hour, and made
	// longer by its lower edge; somebody else's stays where it is
	asked := func(want string) {
		t.Helper()
		got := ""
		select {
		case got = <-src.did:
		case m := <-src.made:
			got = "new " + m.at.String()
		default:
		}
		if got != want {
			t.Errorf("asked for %q, want %q", got, want)
		}
		if len(e.a.overlays) != 0 {
			t.Error("the drag opened the meeting")
			e.a.closeOverlays()
			e.settle(100 * time.Millisecond)
		}
	}
	drag(image.Pt(1280, 605), image.Pt(1280+460, 605+96))
	asked("move Thu 11:00 0s")
	drag(image.Pt(1280, 670), image.Pt(1280, 670+48)) // its lower edge
	asked("move Wed 10:00 1h30m0s")
	drag(image.Pt(1280, 605), image.Pt(1282, 607))
	e.a.closeOverlays() // it was a click
	e.settle(100 * time.Millisecond)
	drag(image.Pt(780, 605), image.Pt(780+460, 605+96))
	e.a.closeOverlays()
	e.settle(100 * time.Millisecond)
	asked("")

	// a meeting opens, and is answered
	v := e.a.views["calendar"].(*views.Calendar)
	for _, c := range []struct {
		at   image.Point // of its title
		name string
	}{{image.Pt(780, 605), "invited"}, {image.Pt(1280, 605), "mine"}} {
		e.click(c.at)
		e.settle(300 * time.Millisecond)
		shot("card-" + c.name)
		if len(e.a.overlays) != 1 {
			t.Errorf("%s: %d overlays", c.name, len(e.a.overlays))
		}
		e.a.closeOverlays()
		e.settle(100 * time.Millisecond)
	}

	for i, m := range []string{"day", "work week", "week", "month"} {
		v.Show(i)
		e.settle(300 * time.Millisecond)
		shot(strings.ReplaceAll(m, " ", "-"))
	}
	e.setDark(true)
	e.settle(200 * time.Millisecond)
	shot("month-dark")
	v.Show(2)
	shot("week-dark")
	e.setDark(false)

	// what the viewer did is told where they did it
	src.told("Reunião criada.")
	e.settle(300 * time.Millisecond)
	shot("told")
}

// A real Slack workspace has no calendar's tab, nor is one written in its
// preferences.
// A huddle for later, from the menu beside a conversation's Huddle button.
func TestScheduleHuddleFromConversation(t *testing.T) {
	e, src, _ := calendarEnv(t, false)
	c := e.a.Core()
	menu := func(ch string) (string, func()) {
		var labels []string
		var do func()
		for _, it := range e.a.huddles().MenuItems(ch) {
			labels = append(labels, it.Header+it.Label)
			if it.Key == "external-huddle" {
				do = it.Do
			}
		}
		return strings.Join(labels, "|"), do
	}
	asked := func(ch string) string {
		t.Helper()
		got, do := menu(ch)
		if got != "Huddle|Iniciar huddle||Agendar para depois|Agendar huddle" || do == nil {
			t.Fatalf("the menu has %s", got)
		}
		do()
		select {
		case s := <-src.did:
			return s
		case <-time.After(5 * time.Second):
			t.Fatal("no form")
			return ""
		}
	}
	for _, cv := range c.RecentSnapshot().Convs {
		want := ""
		switch {
		case cv.Kind == "im" && !strings.HasPrefix(cv.Name, "Slack"):
			want = "huddle  " + cv.User
		case cv.Kind == "mpim":
			name, _ := c.MpdmCustomName(cv.ID)
			want = "huddle " + name + " " + strings.Join(cv.Members, " ")
		case cv.Kind == "channel":
			want = "huddle Huddle de #" + cv.Name + " "
		default:
			continue
		}
		if got := asked(cv.ID); got != want {
			t.Errorf("%s: %q, want %q", cv.Name, got, want)
		}
	}
	// it is told where it was asked for, once
	tell := func(note string) bool {
		said := false
		theme.DrawHook = func(s string) { said = said || s == note }
		defer func() { theme.DrawHook = nil }()
		src.told(note)
		e.settle(300 * time.Millisecond)
		return said
	}
	if p := e.a.router.Current().Page(); p == "calendar" || p == "huddles" {
		t.Fatalf("on the page %s", p)
	}
	if !tell("Huddle agendado.") {
		t.Error("nothing says that it was made")
	}
	if tell("Reunião criada.") {
		t.Error("what the calendar's conversation did is told here")
	}
}

func TestCalendarOnlyWhereThereIsOne(t *testing.T) {
	e, _, _ := calendarEnv(t, true)
	c := e.a.Core()
	raw, _ := json.Marshal([]any{c.Rail().Available, c.RailOrder(), c.RailCustomization()})
	if n := string(raw); c.HasCalendar || strings.Contains(n, core.TabCalendar) {
		t.Errorf("in Slack's rail: %s", n)
	}
	if v := mkPage(e.a, "calendar"); v != nil {
		if _, ok := v.(interface{ Changed() }); ok {
			t.Error("the page opens in Slack")
		}
	}
}

// Answering with a quote, from the chat's own list to what is sent.
func TestReplyWithQuote(t *testing.T) {
	e, _, shot := calendarEnv(t, false)
	ch := ""
	e.until("the chat", 10*time.Second, func() bool {
		for _, id := range e.a.data.core.S.ConvIDs() {
			if c, ok := e.a.data.core.Conv(id); ok && c.Kind == "im" && c.Name == "Ana Modelo" {
				ch = id
			}
		}
		return ch != ""
	})
	e.openChannel(ch)
	e.until("its messages", 10*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	e.settle(300 * time.Millisecond)
	c := e.a.data.core
	pg, err := c.History(t.Context(), ch, "")
	if err != nil {
		t.Fatal(err)
	}
	m := pg.Messages[0]
	if !popups.QuoteShown(c, &m, false) || popups.QuoteShown(c, &m, true) {
		t.Fatal("not offered in the chat, or offered in a thread")
	}
	for _, id := range c.S.ConvIDs() {
		if cv, _ := c.Conv(id); cv.Kind == "channel" {
			o := m
			if o.Channel = id; popups.QuoteShown(c, &o, false) {
				t.Error("offered in a channel, which has threads")
			}
		}
	}
	popups.QuoteMessage(m)
	e.settle(200 * time.Millisecond)
	e.typeText("Fechado, obrigado!")
	e.settle(200 * time.Millisecond)
	shot("quote-writing")
	n := e.loadedMessages(ch)
	e.key(key.NameReturn, 0)
	e.until("it was sent", 10*time.Second, func() bool { return e.loadedMessages(ch) > n })
	e.settle(500 * time.Millisecond)
	shot("quote-sent")
	pg, _ = c.History(t.Context(), ch, "")
	last := pg.Messages[len(pg.Messages)-1]
	if s := string(last.Blocks); !strings.Contains(s, "rich_text_quote") || !strings.Contains(s, "Fechado, obrigado!") || last.ThreadTS != "" {
		t.Errorf("sent %s in %q", s, last.ThreadTS)
	}
	// the next one answers nothing
	e.typeText("outra")
	e.settle(100 * time.Millisecond)
	e.key(key.NameReturn, 0)
	e.until("the next was sent", 10*time.Second, func() bool { return e.loadedMessages(ch) > n+1 })
	pg, _ = c.History(t.Context(), ch, "")
	if s := string(pg.Messages[len(pg.Messages)-1].Blocks); strings.Contains(s, "rich_text_quote") {
		t.Errorf("the quote stayed: %s", s)
	}
}

// A thread opened in Activity knows where it is: it took the pointer's place
// for its own, and the names over a reaction showed far above it.
func TestThreadInActivityKnowsItsPlace(t *testing.T) {
	e, _, _ := calendarEnv(t, false)
	const ch, ts = "C1", "1700000000.000100" // any thread: only its place matters
	pane, org := e.a.ThreadPane(ch, ts), image.Pt(900, 140)
	draw := func() {
		e.a.drain()
		gtx := e.context()
		e.a.beginFullFrame()
		e.a.frame(gtx)
		g := gtx
		g.Constraints = layout.Exact(image.Pt(1200, 1300))
		st := op.Offset(org).Push(gtx.Ops)
		pane(g)
		st.Pop()
		e.a.rootPointer(gtx) // over everything, as in the app's frame
		e.r.Frame(&e.ops)
	}
	draw()
	for _, p := range []image.Point{{1000, 300}, {1700, 1200}, {1200, 700}} {
		e.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(float32(p.X), float32(p.Y))})
		draw()
		draw()
		l, ok := e.a.convoFor(ch, ts).list.(threadList)
		if !ok {
			t.Fatalf("the thread's list is a %T", e.a.convoFor(ch, ts).list)
		}
		if l.Origin != org {
			t.Errorf("with the pointer at %v the thread is at %v, not %v", p, l.Origin, org)
		}
	}
}

// The page takes Google Calendar's keys, also after a dialog over it closed.
func TestCalendarKeys(t *testing.T) {
	e, src, shot := calendarEnv(t, false)
	e.until("the calendar", 10*time.Second, func() bool { c := e.a.Core(); return c != nil && c.HasCalendar })
	e.a.Navigate("calendar")
	e.settle(300 * time.Millisecond)
	page := func() string { // what is shown, in the bar's words
		v := e.a.views[e.a.router.Current()].(*views.Calendar)
		return v.Shown()
	}
	press := func(k key.Name) { e.press(k, 0); e.settle(50 * time.Millisecond) }
	week := page()
	press(key.NameRightArrow)
	if page() == week {
		t.Errorf("the arrow doesn't move: %s", week)
	}
	press("T")
	if page() != week {
		t.Errorf("T: %s, not %s", page(), week)
	}
	press("D")
	day := page()
	if !strings.HasPrefix(day, "Segunda-feira") {
		t.Errorf("D: %s", day)
	}
	press("M")
	if got := page(); got != "Dezembro 2026" && got != "Dezembro de 2026" {
		t.Errorf("M: %s", got)
	}
	press("W")
	if page() != week {
		t.Errorf("W: %s", page())
	}
	press("C")
	select {
	case m := <-src.made:
		if m.at.Hour() != 10 || m.at.Minute() != 0 || m.length != 30*time.Minute {
			t.Errorf("C: %v for %v", m.at, m.length)
		}
	case <-time.After(3 * time.Second):
		t.Error("C asks for nothing")
	}

	e.a.OpenQuickSwitcher() // typing there is no command here
	e.settle(300 * time.Millisecond)
	press("D")
	if page() != week {
		t.Error("a letter typed in a dialog moved the page")
	}
	e.a.closeOverlays()
	e.settle(600 * time.Millisecond)
	press("D")
	if page() != day {
		t.Errorf("after the dialog the keys are dead: %s", page())
	}
	press("W")
	e.move(f32.Pt(230, 136))
	e.settle(700 * time.Millisecond)
	shot("tip")
}
