package ui

import (
	"context"
	"fmt"
	"image"
	"net/url"
	"os"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/fakeslack"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/store"
	"github.com/some-du6e/clack/internal/ui/composer"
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

	// a reply in a thread that isn't open is not what is being read
	a.setBGPluginPending()
	reply := toast("5", in)
	reply.Activation.ThreadTS = "1.0"
	if err := w.sink.Show(reply); err != nil {
		t.Fatal(err)
	}
	a.setBGPluginReady(nil, nil)
	w.until("the reply", 5*time.Second, func() bool { return slices.Contains(shown(), "message 5") })
}

// bring has side i in front.
func (w *tradingPlaces) bring(i int) {
	if w.front() != w.sides[i] {
		w.swap()
	}
}

// dialogs are the types of what is open over the window.
func (w *tradingPlaces) dialogs() (out []string) {
	for _, o := range w.a.overlays {
		if !o.Dismissed() && !invisible(o) {
			out = append(out, fmt.Sprintf("%T", unwrapOverlay(o)))
		}
	}
	return out
}

// What was asked of a workspace and is answered with another in front is for when it is back:
// a channel made in Slack isn't looked for in Teams, nor are its people.
func TestAnsweredInItsWorkspace(t *testing.T) {
	w := newTradingPlaces(t, image.Pt(1200, 800))
	a := w.a
	w.bring(1)
	arrived, let := make(chan struct{}), make(chan struct{})
	var once sync.Once
	w.sides[1].fs.SetHook(func(m string, _ url.Values) (any, bool) {
		if m == "conversations.create" {
			once.Do(func() { close(arrived) })
			<-let
		}
		return nil, false
	})
	m := popups.NewCreateChannelModal(a, popups.CreateChannelOpts{Name: "projeto-novo"})
	a.ShowOverlay(m)
	w.settle(300 * time.Millisecond)
	for range 3 {
		m.Next()
		w.settle(500 * time.Millisecond)
	}
	m.Create()
	select {
	case <-arrived:
	case <-time.After(5 * time.Second):
		t.Fatal("it wasn't asked for")
	}
	w.swap()
	w.settle(300 * time.Millisecond)
	was := a.router.Current()
	close(let)
	w.until("the answer", 10*time.Second, func() bool { return len(a.bgs.later[w.sides[1].core]) > 0 })
	w.settle(300 * time.Millisecond)
	if a.router.Current() != was || len(w.dialogs()) > 0 {
		t.Errorf("in Teams: at %q, which was at %q, with %v open", a.router.Current(), was, w.dialogs())
	}
	w.swap()
	w.until("the channel, and who to add to it", 10*time.Second, func() bool {
		c, ok := a.Core().Conv(a.router.Current().Channel())
		return ok && c.Name == "projeto-novo" && len(w.dialogs()) == 1
	})
	if len(a.bgs.later) != 0 {
		t.Error("it is kept still")
	}

	// of one that was signed out nothing comes
	c := w.sides[0].core
	ran := false
	a.WhenInFront(c, func() { ran = true })
	c.Release()
	a.runLater(a.Core())
	a.WhenInFront(c, func() { ran = true })
	if ran || len(a.bgs.later) != 0 {
		t.Error("it is for a session that ended")
	}
}

// A switch to a workspace that isn't connected ends the session in front: what was being
// written in it is saved first.
func TestPlainSwitchKeepsTheLastWords(t *testing.T) {
	w := newTradingPlaces(t, image.Pt(1200, 800))
	a := w.a
	w.bring(1)
	s, ch := w.sides[1], ""
	for _, id := range s.chans() {
		if c, _ := s.core.Conv(id); c.Kind == "channel" {
			ch = id
			break
		}
	}
	w.openChannel(ch)
	w.until("the field", 20*time.Second, func() bool {
		cv := a.convos[ch+"/"]
		return cv != nil && cv.comp != nil && !cv.compRect.Empty()
	})
	f := w.channelComposer(ch)
	w.settle(300 * time.Millisecond)
	w.typeText("as ultimas palavras")
	w.until("it", 5*time.Second, func() bool { return strings.Contains(f.DocText(), "as ultimas palavras") })
	a.SetSwitchHandoff(func(string, *core.App) (SwitchOutcome, error) { return SwitchOutcome{}, nil })
	a.SetSwitchAccount(func(slack.Creds) {})
	ends := a.data
	a.switchAccount(w.sides[0].creds)
	defer func() { <-ends.stop() }() // it goes on writing its folder, which the test takes away
	if !slices.ContainsFunc(s.fs.LiveDrafts(), func(d fakeslack.Draft) bool {
		return strings.Contains(string(d.Blocks), "as ultimas palavras")
	}) {
		t.Error("it isn't in the workspace's drafts")
	}
}

// The filter asks for the closed DMs again after the answer came with another workspace in front.
func TestFilterAsksAgain(t *testing.T) {
	w := newTradingPlaces(t, image.Pt(1200, 800))
	w.a.sidebar.filter.fetching = true
	w.swap()
	w.swap()
	if w.a.sidebar.filter.fetching {
		t.Error("it waits for it still")
	}
}

// Menus go with a switch, whoever opened them.
func TestMenusGoWithASwitch(t *testing.T) {
	w := newTradingPlaces(t, image.Pt(1200, 800))
	a := w.a
	a.ShowOverlay(newShellMenu(a, image.Pt(20, 20), []MenuItem{{Label: "x"}}))
	a.ShowOverlay(newColorPopover(a, image.Pt(20, 20), "#FF0000", func(string) {}))
	w.settle(200 * time.Millisecond)
	if n := len(w.dialogs()); n != 2 {
		t.Fatalf("%d open", n)
	}
	w.swap()
	w.swap()
	if up := w.dialogs(); len(up) != 0 {
		t.Errorf("%v came back", up)
	}
}

// A message that is being changed as another workspace comes in front is being changed still
// when its own is back, with what was written.
func TestEditGoesOnAfterASwitch(t *testing.T) {
	w := newTradingPlaces(t, image.Pt(1200, 800))
	a := w.a
	for i := range w.sides {
		w.bring(i)
		s, ch := w.sides[i], ""
		for _, id := range s.chans() {
			if c, _ := s.core.Conv(id); c.Kind == "channel" {
				ch = id
				break
			}
		}
		w.openChannel(ch)
		var ts string
		if i == 0 {
			m, err := s.core.Send(t.Context(), core.SendOpts{Channel: ch, Text: "a pauta"})
			if err != nil {
				t.Fatal(err)
			}
			ts = m.TS
		} else { // it keeps nothing of what is sent
			var ev map[string]any
			ts, ev = s.fs.PostQuiet(ch, fakeslack.SelfID, "a pauta")
			s.fs.Push(ev)
		}
		w.until("the message", 20*time.Second, func() bool { return s.core.S.Holds(ch, ts, "") })
		w.settle(300 * time.Millisecond)
		editor := func() *composer.Composer {
			cv := a.convos[ch+"/"]
			if cv == nil {
				return nil
			}
			e, _ := cv.list.(interface{ EditingMessage() *composer.Composer })
			if e == nil {
				return nil
			}
			return e.EditingMessage()
		}
		a.convos[ch+"/"].list.(interface{ Edit(string) }).Edit(ts)
		w.until("its editor", 5*time.Second, func() bool { return editor() != nil && editor().Focused() })
		w.typeText(" de hoje")
		w.until("what was written", 5*time.Second, func() bool { return editor().DocText() == "a pauta de hoje" })
		was := editor()
		w.swap()
		w.settle(300 * time.Millisecond)
		for range 3 {
			runtime.GC()
		}
		if why := a.halfDone(); why == "" {
			t.Errorf("side %d: an update could restart the app with it behind", i)
		}
		w.swap()
		w.openChannel(ch)
		w.until("the editor again", 20*time.Second, func() bool { return editor() != nil })
		if got := editor(); got == was || got.DocText() != "a pauta de hoje" {
			t.Errorf("side %d: it has %q", i, got.DocText())
		}
		w.until("it to be drawn, with the keyboard", 5*time.Second, func() bool { return editor().Focused() })
		w.press(key.NameEscape, 0)
		w.until("it to close", 5*time.Second, func() bool { return editor() == nil })
		w.swap()
		w.swap()
		w.openChannel(ch)
		w.settle(500 * time.Millisecond)
		if editor() != nil {
			t.Errorf("side %d: it was let go of, and it is open", i)
		}
		// left for another conversation, it is gone with its words
		other := ""
		for _, id := range s.chans() {
			if id != ch {
				other = id
				break
			}
		}
		gc := debug.SetGCPercent(-1)
		a.convos[ch+"/"].list.(interface{ Edit(string) }).Edit(ts)
		w.until("its editor once more", 5*time.Second, func() bool { return editor() != nil && editor().Focused() })
		w.typeText(" ou nunca")
		w.openChannel(other)
		w.settle(300 * time.Millisecond)
		w.swap()
		w.swap()
		w.openChannel(ch)
		w.settle(500 * time.Millisecond)
		debug.SetGCPercent(gc)
		if e := editor(); e != nil {
			t.Errorf("side %d: what was left in the same workspace is open again: %q", i, e.DocText())
		}
		// and one whose message is deleted meanwhile has nothing to go on with
		a.convos[ch+"/"].list.(interface{ Edit(string) }).Edit(ts)
		w.until("its editor, for the last time", 5*time.Second, func() bool { return editor() != nil && editor().Focused() })
		w.swap()
		if i == 0 {
			if err := s.core.Delete(t.Context(), ch, ts); err != nil {
				t.Fatal(err)
			}
		}
		w.swap()
		w.openChannel(ch)
		w.until("it to be let go of, or back", 10*time.Second, func() bool { return !composer.AnyEditLeft() })
		if e := editor(); (e != nil) != (i == 1) {
			t.Errorf("side %d: open %t", i, e != nil)
		} else if e != nil {
			e.Close()
		}
	}
}

// A message of the conversation and one of a thread can be changed at once: both go on.
func TestTwoEditsGoOnAfterASwitch(t *testing.T) {
	w := newTradingPlaces(t, image.Pt(1400, 900))
	a, s, ch := w.a, w.sides[0], ""
	w.bring(0)
	for _, id := range s.chans() {
		if c, _ := s.core.Conv(id); c.Kind == "channel" {
			ch = id
			break
		}
	}
	w.openChannel(ch)
	root, err := s.core.Send(t.Context(), core.SendOpts{Channel: ch, Text: "a raiz"})
	if err != nil {
		t.Fatal(err)
	}
	reply, err := s.core.Send(t.Context(), core.SendOpts{Channel: ch, ThreadTS: root.TS, Text: "a resposta"})
	if err != nil {
		t.Fatal(err)
	}
	editor := func(key string) *composer.Composer {
		if cv := a.convos[key]; cv != nil {
			if e, ok := cv.list.(interface{ EditComposer() *composer.Composer }); ok {
				return e.EditComposer()
			}
		}
		return nil
	}
	conv, thread := ch+"/", ch+"/"+root.TS
	edit := func(key, ts, more string) {
		w.until("the message", 20*time.Second, func() bool {
			cv := a.convos[key]
			return cv != nil && cv.list != nil && s.core.S.Holds(ch, ts, strings.TrimPrefix(key, ch+"/"))
		})
		w.settle(500 * time.Millisecond)
		a.convos[key].list.(interface{ Edit(string) }).Edit(ts)
		w.until("its editor", 5*time.Second, func() bool { return editor(key) != nil && editor(key).Focused() })
		w.typeText(more)
		w.settle(200 * time.Millisecond)
	}
	edit(conv, root.TS, " da conversa")
	a.OpenThread(ch, root.TS)
	edit(thread, reply.TS, " da thread")
	w.swap()
	w.settle(300 * time.Millisecond)
	w.swap()
	w.openChannel(ch)
	w.until("the conversation's", 10*time.Second, func() bool { e := editor(conv); return e != nil && e.DocText() == "a raiz da conversa" })
	a.OpenThread(ch, root.TS)
	w.until("the thread's", 10*time.Second, func() bool { e := editor(thread); return e != nil && e.DocText() == "a resposta da thread" })
	editor(conv).Close() // nothing is being written for the tests after this one
	editor(thread).Close()
}

// What was asked of a session that connects again is answered to the dialog that waits for
// it; of one that ended, to nobody.
// What was written in a message that is being changed stays while the list doesn't know of
// the message: it came back with more than a page unread, under one of yours that failed.
func TestEditGoesOnPastAGap(t *testing.T) {
	w := newTradingPlaces(t, image.Pt(1200, 800))
	w.bring(1)
	s := w.sides[1]
	ch := s.chans()[slices.IndexFunc(s.chans(), func(id string) bool { c, _ := s.core.Conv(id); return c.Kind == "channel" })]
	w.openChannel(ch)
	s.fs.SetHook(func(m string, _ url.Values) (any, bool) {
		return map[string]any{"ok": false, "error": "cannot_post"}, m == "chat.postMessage"
	})
	if _, err := s.core.Send(t.Context(), core.SendOpts{Channel: ch, Text: "não foi"}); err == nil {
		t.Fatal("it was sent")
	}
	s.fs.SetHook(nil)
	ts, ev := s.fs.PostQuiet(ch, fakeslack.SelfID, "a pauta")
	s.fs.Push(ev)
	w.until("the message", 20*time.Second, func() bool { return s.core.S.Holds(ch, ts, "") })
	w.settle(300 * time.Millisecond)
	list := w.a.convos[ch+"/"].list.(interface {
		Edit(string)
		EditingMessage() *composer.Composer
	})
	list.Edit(ts)
	w.until("its editor", 5*time.Second, func() bool { return list.EditingMessage() != nil && list.EditingMessage().Focused() })
	w.typeText(" de hoje")
	w.swap()
	w.settle(300 * time.Millisecond)
	for i := range 130 {
		s.fs.PostQuiet(ch, "", fmt.Sprint("depois ", i))
	}
	if _, err := s.core.Refresh(t.Context(), ch); err != nil {
		t.Fatal(err)
	}
	w.swap()
	w.openChannel(ch)
	w.settle(1500 * time.Millisecond)
	e, _ := w.a.convos[ch+"/"].list.(interface{ EditingMessage() *composer.Composer })
	if e.EditingMessage() == nil && composer.EditLeft(s.core, ch, "", func(string) bool { return false }) != ts {
		t.Error("what was written is gone")
	}
	if ed := e.EditingMessage(); ed != nil {
		ed.Close()
	}
	composer.ForgetCore(s.core)
}

func TestAnsweredAfterConnectingAgain(t *testing.T) {
	w := newTradingPlaces(t, image.Pt(1200, 800))
	w.bring(0)
	for i, want := range []bool{true, false} {
		old, did := core.New(w.sides[i].core.C, store.New(t.TempDir())), false
		old.Release()
		w.a.WhenInFront(old, func() { did = true })
		if did != want {
			t.Errorf("session of side %d, with 0 in front: answered %t", i, did)
		}
	}
}
