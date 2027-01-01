package ui

import (
	"context"
	"fmt"
	"image"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/layout"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/fakeslack"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/store"
	"github.com/some-du6e/clack/internal/ui/popups"
)

// tradingPlaces is a window with Teams and a Slack workspace in it, both
// connected, which trade places as cmd/clack has them do.
type tradingPlaces struct {
	*perfEnv
	t      *testing.T
	sides  [2]*side // Teams' and Slack's
	demo   *demo.Session
	world  *demo.World
	center *fakeCenter
	routes *BGRoutes
	sink   *BGOSSink
}

type side struct {
	creds slack.Creds
	core  *core.App
	cache string
	fs    *fakeslack.Server
	mon   *BGMonitor
	names map[string]bool // of its conversations and people, and not of the other's
}

func newTradingPlaces(t *testing.T, size image.Point) *tradingPlaces {
	t.Helper()
	e, s, _ := tackWindow(t, "pt-BR", size, 1)
	a := e.a
	w := &tradingPlaces{perfEnv: e, t: t, demo: s, world: s.World, center: newFakeCenter(), routes: NewBGRoutes(a.OpenBackgroundNotification)}
	a.notify = newMacNotifier(w.center)
	fs := themeNewWorkspace(t)
	creds := fs.Creds()
	creds.Team = "T0SLACK001" // every fake has the same one
	cache := t.TempDir()
	w.sides[0] = &side{creds: a.Core().C.Creds, core: a.Core(), cache: t.TempDir(), fs: s.FS}
	w.sides[1] = &side{creds: creds, core: core.New(slack.New(creds), store.New(cache)), cache: cache, fs: fs}
	var err error
	if w.sink, err = a.NewBGOSSink(w.routes, func(string) bool { return false }); err != nil {
		t.Fatal(err)
	}
	a.SetSwitchAccount(func(c slack.Creds) { t.Errorf("signed in again as %s", c.Team) })
	a.SetCurrentWorkspaceID(func() string { return WorkspaceKey(a.Core()) })
	a.SetWorkspaceHandlers(func() (out []Workspace) {
		for i, s := range w.sides {
			out = append(out, Workspace{ID: WorkspaceKey(s.core), Name: []string{"Contoso", "Fake Club"}[i]})
		}
		return out
	}, nil, func(key string) { a.SwitchWorkspace(w.of(key).creds) })
	a.SetBackgroundCores(func(key string) *core.App {
		if s := w.of(key); s != nil && s.core != a.Core() {
			return s.core
		}
		return nil
	})
	a.SetSwitchHandoff(func(target string, live *core.App) (SwitchOutcome, error) {
		to := w.of(target)
		return SwitchOutcome{Taken: true, Attach: func() {
			to.core.SetBackgroundMode(false)
			if live != nil {
				live.SetBackgroundMode(true)
			}
			w.behind(to, false)
			w.behind(w.of(WorkspaceKey(live)), true)
			a.Attach(to.core, to.cache)
			a.data.start(a)
		}}, nil
	})
	t.Cleanup(func() {
		for _, s := range w.sides {
			w.behind(s, false)
		}
		for _, s := range w.sides {
			if s.core != a.Core() {
				_ = s.core.Close()
			}
		}
	})
	w.swap()
	w.swap()
	w.learn()
	return w
}

func (w *tradingPlaces) of(key string) *side {
	for _, s := range w.sides {
		if s != nil && WorkspaceKey(s.core) == key {
			return s
		}
	}
	return nil
}

// behind has s's notifications come from behind the other, or not any more.
func (w *tradingPlaces) behind(s *side, on bool) {
	switch {
	case s == nil || on == (s.mon != nil):
	case on:
		m, err := StartBGMonitor(BGMonitorConfig{Account: WorkspaceKey(s.core), Core: s.core, Sink: w.sink, Routes: w.routes, Gate: w.a.BackgroundNotifyGate(),
			Huddle: w.a.BackgroundHuddle, OnUnread: w.a.SetBackgroundUnread})
		if err != nil {
			w.t.Error(err)
			return
		}
		s.mon = m
	default:
		s.mon.Stop()
		s.mon = nil
		w.a.ClearBackgroundUnread(WorkspaceKey(s.core))
	}
}

// front is the side in the window, nil between two.
func (w *tradingPlaces) front() *side {
	if c := w.a.Core(); c != nil {
		return w.of(WorkspaceKey(c))
	}
	return nil
}

func (w *tradingPlaces) settled() bool {
	return w.a.data != nil && !w.a.data.booted.IsZero() && w.a.login == nil
}

// chans are the channels of the one in front, which are in its sidebar.
func (w *tradingPlaces) chans() []string {
	if f := w.front(); f != nil {
		return f.chans()
	}
	return nil
}

func (s *side) chans() (out []string) {
	for _, id := range s.core.S.ConvIDs() {
		if c, ok := s.core.Conv(id); ok && (c.Member || c.User != "") && !c.IsArchived {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// swap puts the other workspace in front.
func (w *tradingPlaces) swap() {
	w.t.Helper()
	w.until("the workspace in front", 30*time.Second, w.settled)
	to := w.sides[0]
	if w.front() == to {
		to = w.sides[1]
	}
	w.a.requestSwitch(WorkspaceKey(to.core))
	w.until("the other workspace", 30*time.Second, func() bool { return w.a.Core() == to.core && w.settled() })
}

// learn notes what is of each and not of the other, to know it where it isn't.
func (w *tradingPlaces) learn() {
	all := [2]map[string]bool{}
	for i, s := range w.sides {
		all[i] = map[string]bool{}
		for _, id := range s.core.S.ConvIDs() {
			if c, ok := s.core.Conv(id); ok && len(c.Name) > 5 {
				all[i][c.Name] = true
			}
		}
		for _, id := range s.core.S.UserIDs() {
			if u, ok := s.core.User(id); ok && len(u.Name) > 5 {
				all[i][u.Name] = true
			}
		}
	}
	for i, s := range w.sides {
		s.names = map[string]bool{}
		for n := range all[i] {
			if !all[1-i][n] {
				s.names[n] = true
			}
		}
	}
}

// strangers are the names drawn that are of the workspace behind.
func (w *tradingPlaces) strangers(drawn []string) (out []string) {
	f := w.front()
	for _, s := range w.sides {
		if f == nil || s == f {
			continue
		}
		for _, d := range drawn {
			if d = strings.TrimLeft(strings.TrimSpace(d), "#@"); s.names[d] {
				out = append(out, d)
			}
		}
	}
	return out
}

// Two workspaces that trade places again and again are each as they were: with
// their own conversations, what was being written in them, and nothing of the
// other's. And nothing is left behind by a trade.
func TestBackAndForth(t *testing.T) {
	hubs := func() int {
		stacks := make([]byte, 16<<20)
		return strings.Count(string(stacks[:runtime.Stack(stacks, true)]), "messages.(*hub).run(")
	}
	others := hubs() // of the tests before
	w := newTradingPlaces(t, image.Pt(1200, 800))
	open := [2]string{}
	for i, s := range w.sides {
		for _, id := range s.core.S.ConvIDs() {
			if c, ok := s.core.Conv(id); ok && c.Kind == "channel" && c.Member && open[i] == "" {
				open[i] = id
			}
		}
		if len(s.names) < 10 {
			t.Fatalf("side %d has %d names of its own", i, len(s.names))
		}
	}
	trades := 12
	if n := os.Getenv("TACK_TRADES"); n != "" {
		_, _ = fmt.Sscan(n, &trades)
	}
	texts, before := [2]string{}, 0
	for n := range trades {
		i := slices.Index(w.sides[:], w.front())
		w.openChannel(open[i])
		w.until("the field", 20*time.Second, func() bool {
			cv := w.a.convos[open[i]+"/"]
			return cv != nil && cv.comp != nil && !cv.compRect.Empty()
		})
		field := w.channelComposer(open[i])
		said := func() string { return strings.TrimSpace(field.DocText()) }
		if !w.untilSoft(10*time.Second, func() bool { return said() == texts[i] }) {
			t.Fatalf("trade %d: the field says %q; what was being written is %q", n, said(), texts[i])
		}
		w.typeText(fmt.Sprint(n, " "))
		w.until("the field to take it", 5*time.Second, func() bool { return said() != texts[i] })
		texts[i] = said()
		w.settle(300 * time.Millisecond)
		if s := w.strangers(w.drawnFrame()); len(s) > 0 {
			t.Errorf("trade %d: of the other workspace: %q", n, s)
		}
		w.swap()
		if n == 3 {
			w.settle(time.Second)
			before = runtime.NumGoroutine()
		}
	}
	w.settle(2 * time.Second)
	if n := hubs() - others; n > 2 {
		t.Errorf("%d message hubs going, of two workspaces", n)
	}
	if n := runtime.NumGoroutine(); n > before+40 {
		t.Errorf("%d goroutines, from %d after the first trades", n, before)
	}
	for i, s := range w.sides {
		for _, d := range s.fs.LiveDrafts() {
			if other := texts[1-i]; other != "" && strings.Contains(string(d.Blocks), other) {
				t.Errorf("side %d keeps what was written in the other: %s", i, d.Blocks)
			}
		}
	}
}

// What is asked for in a workspace, and how it is, is its own: the last conversation opened,
// the pause of its notifications, also one the schedule makes, and what is muted in it. And
// the menus say how it is now, wherever it was changed.
func TestEachWorkspaceIsItsOwn(t *testing.T) {
	w := newTradingPlaces(t, image.Pt(1200, 800))
	ctx := context.Background()
	teams, slack := w.sides[0].core, w.sides[1].core
	var has func(items []popups.MenuItem, key string) bool
	has = func(items []popups.MenuItem, key string) bool {
		return slices.ContainsFunc(items, func(it popups.MenuItem) bool { return it.Key == key || has(it.Sub, key) })
	}
	paused := func() bool {
		return has(popups.NewUserMenu(w.a, image.Pt(10, 10)).Items(), popups.LabelKey("Resume notifications"))
	}
	first, second := w.sides[0].chans()[0], w.sides[1].chans()[0]
	w.openChannel(first)
	if got := popups.LatestConversation(); got != first {
		t.Errorf("the last conversation is %q, not %q", got, first)
	}
	if err := teams.SetDND(ctx, 30); err != nil {
		t.Fatal(err)
	}
	w.until("the pause in the menu", 5*time.Second, paused)
	w.swap()
	if got := popups.LatestConversation(); got == first {
		t.Error("the last conversation is the other workspace's")
	}
	if paused() {
		t.Error("the other workspace's pause is in the menu")
	}
	w.openChannel(second)
	w.swap()
	if !paused() {
		t.Error("the pause isn't in the menu of its workspace any more")
	}
	if err := teams.EndPause(ctx); err != nil {
		t.Fatal(err)
	}
	w.until("the pause to go", 5*time.Second, func() bool { return !paused() })

	// outside the hours notifications may come in, and then only this time
	w.sides[0].fs.SetPrefs(map[string]any{"dnd_enabled": true, "dnd_days": "every_day",
		"dnd_end_hour": time.Now().Add(2 * time.Hour).Format("15:04"), "dnd_start_hour": time.Now().Add(-2 * time.Hour).Format("15:04")})
	if err := teams.LoadDND(ctx); err != nil {
		t.Fatal(err)
	}
	if !paused() {
		t.Fatal("no pause outside the hours")
	}
	if err := teams.EndPause(ctx); err != nil {
		t.Fatal(err)
	}
	if teams.DNDHeld() || paused() {
		t.Error("the schedule's pause goes on")
	}

	if err := teams.Mute(ctx, first, true); err != nil {
		t.Fatal(err)
	}
	w.until("it muted", 5*time.Second, func() bool { return popups.IsMuted(w.a, first) })
	w.world.SetMuted(first, false)
	w.until("it heard again, from elsewhere", 10*time.Second, func() bool { return !popups.IsMuted(w.a, first) })
	if slack.DNDHeld() {
		t.Error("the other workspace is paused")
	}
}

// With more than one workspace, a notification says which one it is of, in front or not.
func TestNotificationOfWhichWorkspace(t *testing.T) {
	w := newTradingPlaces(t, image.Pt(1200, 800))
	teams := w.sides[0].core
	dm, who := "", core.User{}
	for _, id := range teams.S.ConvIDs() {
		if c, ok := teams.Conv(id); ok && c.Kind == "im" && c.User != "" && !strings.HasPrefix(id, "D0TACK") && dm == "" {
			if u, ok := teams.User(c.User); ok && !u.IsBot && u.ID != teams.Self().ID {
				dm, who = id, u
			}
		}
	}
	teams.S.RLock()
	name := teams.S.TeamName
	teams.S.RUnlock()
	if dm == "" || name == "" {
		t.Fatal("nobody to write to")
	}
	under := noteUnderTitle
	t.Cleanup(func() { noteUnderTitle = under })
	said := 0
	tell := func(where, title, subtitle string) {
		t.Helper()
		said++
		w.world.Receive(dm, slack.Message{User: who.ID, Text: fmt.Sprint("mensagem ", said)})
		n := w.center.waitShown(t, w.a, said)
		if n.Title != title || n.Subtitle != subtitle || !strings.Contains(n.Body, fmt.Sprint("mensagem ", said)) {
			t.Errorf("%s: %q, %q, %q", where, n.Title, n.Subtitle, n.Body)
		}
	}
	line := nsGrowl.T("[{team_domain}] from {name}", "team_domain", name, "name", who.Name)
	noteUnderTitle = true
	tell("in front", name, who.Name)
	noteUnderTitle = false
	tell("in front, in a line", line, "")
	w.swap()
	line = nsGrowl.T("[{team_domain}] from {name}", "team_domain", name, "name", who.Name)
	tell("behind, in a line", line, "")
	noteUnderTitle = true
	tell("behind", name, who.Name)
	w.a.ws.list = func() []Workspace { return make([]Workspace, 1) }
	w.swap()
	tell("the only one", nsGrowl.T("New message from {name}", "name", who.Name), "")
}

// A dialog stays with its workspace when another comes in front with it open, as on a click
// on a notification, and is there again with it. A menu closes.
func TestDialogStaysWithItsWorkspace(t *testing.T) {
	w := newTradingPlaces(t, image.Pt(1200, 800))
	a := w.a
	up := func() (n int) {
		for _, o := range a.overlays {
			if !o.Dismissed() && !invisible(o) {
				n++
			}
		}
		return n
	}
	a.openStatusFromShortcut()
	w.settle(200 * time.Millisecond)
	a.ShowOverlay(popups.NewUserMenu(a, image.Pt(10, 10)))
	a.ShowOverlay(popups.NewPopover(a, func(layout.Context) layout.Dimensions { return layout.Dimensions{} }, popups.PopoverOpts{}))
	w.settle(200 * time.Millisecond)
	if up() != 3 || !a.singleUp(singleStatus) {
		t.Fatalf("%d open", up())
	}
	a.fm().option = "1_hour"
	a.sidebar.filter.ed.SetText("geral")
	a.sidebar.edit.on, a.sidebar.edit.sel = true, map[string]bool{w.sides[0].chans()[0]: true}
	width := a.sidebar.width
	w.settle(200 * time.Millisecond)
	a.Toast("of this one")
	w.swap()
	if up() != 0 || a.singleUp(singleStatus) {
		t.Errorf("%d of the other workspace's are open", up())
	}
	if a.toast.text != "" {
		t.Errorf("there is a toast of the other workspace's: %q", a.toast.text)
	}
	if a.teamIconShown != "" && a.teamIconShown != a.teamIconURL() {
		t.Error("the icon is the other workspace's")
	}
	if got := a.fm().option; got == "1_hour" {
		t.Errorf("the focus mode is for %s, as the other workspace's", got)
	}
	if s := &a.sidebar; s.filter.ed.Len() > 0 || s.edit.on || len(s.edit.sel) > 0 {
		t.Errorf("the sidebar is filtered by %q and organizes %v, as the other workspace's", s.filter.ed.Text(), s.edit.sel)
	} else if s.width != width {
		t.Errorf("the sidebar is %d wide, from %d", s.width, width)
	}
	if why := a.halfDone(); why == "" {
		t.Error("an update could restart the app with a dialog open")
	}
	w.swap()
	w.settle(200 * time.Millisecond)
	if up() != 1 || !a.singleUp(singleStatus) {
		t.Errorf("back, %d are open", up())
	}
	if got := a.fm().option; got != "1_hour" {
		t.Errorf("back, the focus mode is for %s", got)
	}
	if s := &a.sidebar; s.filter.ed.Text() != "geral" || !s.edit.on || len(s.edit.sel) != 1 || len(s.rows) == 0 {
		t.Errorf("back, the sidebar is filtered by %q, organizes %v and has %d rows", s.filter.ed.Text(), s.edit.sel, len(s.rows))
	}
	a.dismissTop()
	w.settle(200 * time.Millisecond)
	w.swap()
	w.swap()
	if up() != 0 || a.singleUp(singleStatus) || a.dialogsAside() {
		t.Errorf("closed, %d are open", up())
	}
}

// A message to a workspace behind is told also when it comes while another is coming in front,
// once that one's plugins are known: but for the conversation that is being read by then.
func TestToldOfWhileChanging(t *testing.T) {
	w := newTradingPlaces(t, image.Pt(1200, 800))
	a := w.a
	w.settle(200 * time.Millisecond)
	behind := w.sides[1]
	if w.front() == behind {
		behind = w.sides[0]
	}
	in := behind.chans()[0]
	toast := func(ts, ch string) BGToast {
		k := WorkspaceKey(behind.core)
		return BGToast{Account: k, ID: "n" + ts, Title: "Someone", Body: "message " + ts, Activation: BGActivation{Account: k, Channel: ch, TS: ts}}
	}
	shown := func() (out []string) {
		w.center.mu.Lock()
		defer w.center.mu.Unlock()
		for _, n := range w.center.shown {
			if strings.HasPrefix(n.Body, "message ") {
				out = append(out, n.Body)
			}
		}
		return out
	}
	a.setBGPluginPending()
	for _, n := range []BGToast{toast("1", in), toast("2", in)} {
		if err := w.sink.Show(n); err != nil {
			t.Fatal(err)
		}
	}
	w.settle(200 * time.Millisecond)
	if got := shown(); len(got) != 0 {
		t.Fatalf("%q came before the plugins did", got)
	}
	a.bgs.held[0].at = time.Now().Add(-time.Hour)
	a.setBGPluginReady(nil, nil)
	w.until("the message", 5*time.Second, func() bool { return slices.Equal(shown(), []string{"message 2"}) })

	w.swap()
	w.openChannel(in)
	a.focused = true
	a.setBGPluginDetached()
	for _, n := range []BGToast{toast("3", in), toast("4", behind.chans()[1])} {
		if err := w.sink.Show(n); err != nil {
			t.Fatal(err)
		}
	}
	a.setBGPluginReady(nil, nil)
	w.until("the other conversation's message", 5*time.Second, func() bool { return slices.Equal(shown(), []string{"message 2", "message 4"}) })
}
