package ui

import (
	"encoding/json"
	"image"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/desktop"
	"github.com/some-du6e/clack/internal/fakeslack"
	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/store"
	"github.com/some-du6e/clack/internal/ui/huddleui"
)

// teamsBehind is Tack's window with a Slack workspace in front and Teams
// behind it, as cmd/clack leaves them after a switch.
type teamsBehind struct {
	*perfEnv
	teams    *core.App
	push     *fakeslack.Server // Teams'
	world    *demo.World       // and what is in it
	slacks   *fakeslack.Server // and of the one in front
	dm, who  string            // somebody in Teams, and the conversation with them
	name     string
	center   *fakeCenter
	rang     []string
	switched []string // the workspaces asked for
}

func newTeamsBehind(t *testing.T) *teamsBehind {
	t.Helper()
	e, s, _ := tackWindow(t, "pt-BR", image.Pt(1180, 760), 1)
	w := &teamsBehind{perfEnv: e, teams: e.a.Core(), push: s.FS, world: s.World, center: newFakeCenter()}
	a := e.a
	a.notify = newMacNotifier(w.center)
	w.teams.SetExperimentGroup("desktop_notification_actions", "on")
	for _, id := range w.teams.S.ConvIDs() {
		if c, ok := w.teams.S.Conv(id); ok && c.IsIM && c.User != "" && !strings.HasPrefix(id, "D0TACK") && w.dm == "" {
			if u, ok := w.teams.User(c.User); ok && !u.IsBot && u.ID != w.teams.Self().ID {
				w.dm, w.who, w.name = id, c.User, u.Name
			}
		}
	}
	if w.dm == "" {
		t.Fatal("no conversation with anybody")
	}
	a.SetWorkspaceHandlers(func() []Workspace { return nil }, nil, func(key string) { w.switched = append(w.switched, key) })
	a.SetDetachHandler(func(string, *core.App) error { return nil })
	a.SetBackgroundCores(func(key string) *core.App {
		if key == WorkspaceKey(w.teams) && a.Core() != w.teams {
			return w.teams
		}
		return nil
	})
	w.front(t, func() {
		fs := themeNewWorkspace(t)
		w.slacks = fs
		cache, creds := t.TempDir(), fs.Creds()
		creds.Team = "T0INFRONT1" // every fake has the same one
		a.Attach(core.New(slack.New(creds), store.New(cache)), cache)
	})
	routes := NewBGRoutes(a.OpenBackgroundNotification)
	sink, err := a.NewBGOSSink(routes, func(string) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	m, err := StartBGMonitor(BGMonitorConfig{Account: WorkspaceKey(w.teams), Core: w.teams, Sink: sink, Routes: routes, Gate: func() bool { return true }, Huddle: a.BackgroundHuddle})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Stop(); _ = w.teams.Close() })
	return w
}

// front changes the workspace in front for the one attach opens.
func (w *teamsBehind) front(t *testing.T, attach func()) {
	t.Helper()
	if _, err := w.a.DetachForeground(WorkspaceKey(w.a.Core())); err != nil {
		t.Fatal(err)
	}
	attach()
	w.a.data.start(w.a)
	w.until("the other workspace", 30*time.Second, func() bool { return !w.a.data.booted.IsZero() && w.a.login == nil })
}

// quiet keeps c's windows and its sounds to the test.
func (w *teamsBehind) quiet(c *huddleui.Controller) *huddleui.Controller {
	c.NoWindow = true
	c.Ring = func(f string) { w.a.Post(func() { w.rang = append(w.rang, f) }) }
	c.Tweak = func(o *huddle.Options) { o.Device = huddle.NewToneDevice(440) }
	return c
}

// Somebody calls on Teams while a Slack workspace is in front: it rings, with
// the caller's name, and answering joins there without leaving what is in
// front (Slack's XWSHuddleInvite).
func TestCallFromTheWorkspaceBehind(t *testing.T) {
	w := newTeamsBehind(t)
	a := w.a
	in, out := w.quiet(a.huddlesOf(w.teams)), w.quiet(a.huddles())
	if in == out {
		t.Fatal("the two workspaces share their huddles")
	}
	w.push.PushHuddleInvite(w.dm, "R0BEHIND01", w.who)
	u := w.center.waitShown(t, a, 1)
	if !strings.Contains(u.Body, w.name) {
		t.Errorf("the notification says %q; want %s in it", u.Body, w.name)
	}
	w.until("the ring", 10*time.Second, func() bool { return len(w.rang) == 1 })
	if inv, ok := in.Incoming(); !ok || inv.Channel != w.dm || inv.Sender != w.who || !inv.Window {
		t.Errorf("Teams' invite: %+v, %v", inv, ok)
	}
	if inv, ok := out.Incoming(); ok {
		t.Errorf("the workspace in front has the invite too: %+v", inv)
	}

	fk := huddle.NewFake(nil, t.Errorf)
	t.Cleanup(fk.Close)
	in.Client, in.SelfID = fk.Caller(), huddle.FakeSelfUser
	t.Cleanup(in.Close)
	front := a.Core()
	w.center.respond(a, desktop.UserNotificationEvent{ID: u.ID, Kind: "action", Index: slices.IndexFunc(u.Actions, func(s string) bool { return s == "Entrar" || s == "Join" })})
	w.until("the huddle", 30*time.Second, func() bool {
		s := in.Session()
		return s != nil && s.State().Phase == huddle.Connected
	})
	if a.Core() != front || len(w.switched) != 0 {
		t.Errorf("answering changed the workspace in front (asked for %v)", w.switched)
	}

	// its bar is in the window, with the other person's name
	w.until("the bar", 10*time.Second, func() bool {
		return slices.ContainsFunc(w.drawnFrame(), func(s string) bool { return strings.Contains(s, w.name) })
	})
	w.shotTo(t, os.Getenv("TACK_INLINE_SHOTS_DIR"), "call-behind")
	// and has a row of its own: no conversation under it
	if p := w.grab(image.Rect(700, 712, 701, 713)); len(p) >= 3 && int(p[0])+int(p[1])+int(p[2]) > 3*128 {
		t.Errorf("the conversation goes on under the bar (%v)", p[:3])
	}
	if a.calling() != in || !a.inHuddle() || a.ActiveHuddleChannel() != "" {
		t.Errorf("the huddle you're in: bar of Teams' %v, in one %v, of the workspace in front %q", a.calling() == in, a.inHuddle(), a.ActiveHuddleChannel())
	}

	// one huddle for all: starting one here leaves that one
	fk2 := huddle.NewFake(nil, t.Errorf)
	t.Cleanup(fk2.Close)
	out.Client, out.SelfID = fk2.Caller(), huddle.FakeSelfUser
	t.Cleanup(out.Close)
	a.StartHuddle(a.Core().S.ConvIDs()[0])
	w.until("the huddle here", 30*time.Second, func() bool {
		s := out.Session()
		return in.Session() == nil && s != nil && s.State().Phase == huddle.Connected
	})
	if a.calling() != out {
		t.Error("the bar is still the other workspace's")
	}
	a.toggleHuddle() // the shortcut
	w.until("out of it", 10*time.Second, func() bool { return !a.inHuddle() })
}

// The notification's click opens the conversation, which is in the workspace
// behind: that one comes to the front first.
func TestCallBehindOpensItsConversation(t *testing.T) {
	w := newTeamsBehind(t)
	a := w.a
	in := w.quiet(a.huddlesOf(w.teams))
	w.push.PushHuddleInvite(w.dm, "R0BEHIND02", w.who)
	u := w.center.waitShown(t, a, 1)
	w.center.respond(a, desktop.UserNotificationEvent{ID: u.ID, Kind: "click", Index: -1})
	w.until("the switch", 10*time.Second, func() bool { return len(w.switched) == 1 })
	if w.switched[0] != WorkspaceKey(w.teams) {
		t.Fatalf("switched to %q", w.switched[0])
	}
	w.front(t, func() { a.Attach(w.teams, t.TempDir()) })
	w.until("the conversation", 10*time.Second, func() bool { return a.router.Current().Channel() == w.dm })
	if a.huddles() != in {
		t.Error("Teams came back with other huddles")
	}
	if _, ok := in.Incoming(); !ok {
		t.Error("the call stopped ringing")
	}
	// the caller hangs up, and that is heard in front too
	w.push.PushHuddleInviteCancel(w.dm)
	w.until("the end of it", 10*time.Second, func() bool { _, ok := in.Incoming(); return !ok })
}

// A huddle goes on when another workspace comes to the front, and comes back
// with its own.
func TestHuddleGoesOnBehind(t *testing.T) {
	w := newTeamsBehind(t)
	a := w.a
	fk := huddle.NewFake(nil, t.Errorf)
	t.Cleanup(fk.Close)
	out := w.quiet(a.huddles())
	out.Client, out.SelfID = fk.Caller(), huddle.FakeSelfUser
	t.Cleanup(out.Close)
	slackCore := a.Core()
	ch := slackCore.S.ConvIDs()[0]
	a.StartHuddle(ch)
	w.until("the huddle", 30*time.Second, func() bool {
		s := out.Session()
		return s != nil && s.State().Phase == huddle.Connected
	})
	w.front(t, func() { a.Attach(w.teams, t.TempDir()) })
	t.Cleanup(func() { _ = slackCore.Close() })
	if out.Session() == nil {
		t.Fatal("the huddle ended with the switch")
	}
	conv, _ := slackCore.Conv(ch)
	title := conv.Name
	if conv.Kind == "im" {
		u, _ := slackCore.User(conv.User)
		title = u.Name
	}
	w.until("its bar", 10*time.Second, func() bool {
		return a.calling() == out && slices.ContainsFunc(w.drawnFrame(), func(s string) bool { return strings.Contains(s, title) })
	})
	w.shotTo(t, os.Getenv("TACK_INLINE_SHOTS_DIR"), "call-goes-on")
	if in := a.huddles(); in == out || in.Active() {
		t.Error("Teams says it has the huddle")
	}
	// what its window asks for comes there, and what the window in front asked of it waits
	for _, h := range a.hud.list {
		if h.Core() != slackCore {
			continue
		}
		there, here := false, false
		h.WhenInFront(slackCore, func() { there = true })
		a.WhenInFront(slackCore, func() { here = true })
		if !there || here {
			t.Errorf("answered in the huddle's window: %t, and in the one of Teams: %t", there, here)
		}
	}
	// a call from there doesn't ring over the one you're in, it only shows
	in := w.quiet(a.huddles())
	w.push.PushHuddleInvite(w.dm, "R0BEHIND03", w.who)
	w.until("the invite", 10*time.Second, func() bool { inv, ok := in.Incoming(); return ok && inv.Window })
	w.settle(300 * time.Millisecond)
	if len(w.rang) != 0 {
		t.Errorf("it rang over a huddle: %v", w.rang)
	}
}

// Who is in a huddle of the workspace behind may have to be asked for: the
// switch to it doesn't wait for a slow network.
func TestSwitchDoesntWaitForHuddleNames(t *testing.T) {
	w := newTeamsBehind(t)
	fs := themeNewWorkspace(t)
	creds := fs.Creds()
	creds.Team = "T0BEHIND01"
	behind := core.New(slack.New(creds), store.New(t.TempDir()))
	t.Cleanup(func() { _ = behind.Close() })
	if err := behind.Boot(t.Context()); err != nil {
		t.Fatal(err)
	}
	behind.SetRealtime(true)
	w.until("the socket", 10*time.Second, func() bool { return fs.Sockets() > 0 })
	m, err := StartBGMonitor(BGMonitorConfig{Account: WorkspaceKey(behind), Core: behind, Sink: &bgFakeSink{}, Gate: func() bool { return true }, Huddle: w.a.BackgroundHuddle})
	if err != nil {
		t.Fatal(err)
	}
	ids := behind.S.ConvIDs()
	i := slices.IndexFunc(ids, func(id string) bool { c, ok := behind.S.Conv(id); return ok && !c.IsIM && !c.IsMPIM })
	var asked atomic.Int32
	done := make(chan struct{})
	fs.SetEdgeHook(func(method string, _ map[string]json.RawMessage) (any, bool) {
		if method == "edge/users/info" {
			asked.Add(1)
			select { // a slow network
			case <-done:
			case <-time.After(6 * time.Second):
			}
		}
		return nil, false
	})
	fs.PushHuddleRoom("sh_room_join", ids[i], "R0STRANGER", []string{"U0STRANGER1"}, time.Now().Unix(), nil)
	w.until("the question", 10*time.Second, func() bool { return asked.Load() > 0 })
	at := time.Now()
	m.Stop() // cmd/clack's moveMonitors, on the window's goroutine
	if d := time.Since(at); d > 3*time.Second {
		t.Errorf("it waited %v", d.Round(time.Millisecond))
	}
	close(done)
}

// takenBack is a notification center that says what is withdrawn from it.
type takenBack struct {
	*fakeCenter
	ids chan string
}

func (c takenBack) Withdraw(id string) { c.ids <- id }

// The workspace is signed out while somebody calls in it: Join and Decline go
// with it. And one signed out in a huddle is let go when the huddle ends.
func TestSignedOutInACall(t *testing.T) {
	w := newTeamsBehind(t)
	a := w.a
	c := takenBack{w.center, make(chan string, 8)}
	a.notify = newMacNotifier(c)
	in := w.quiet(a.huddlesOf(w.teams))
	w.push.PushHuddleInvite(w.dm, "R0BEHIND09", w.who)
	u := w.center.waitShown(t, a, 1)
	w.settle(200 * time.Millisecond)
	a.ReleaseHuddles(w.teams) // cmd/clack's signedOut
	w.until("the notification to go", 10*time.Second, func() bool { return len(c.ids) > 0 })
	if id := <-c.ids; id != u.ID {
		t.Errorf("%q went; want %q", id, u.ID)
	}
	if _, ok := in.Incoming(); ok {
		t.Error("it goes on ringing")
	}

	var h *workspaceHuddles
	a.huddlesOf(w.teams) // opened again
	for _, o := range a.hud.list {
		if o.ctl == in {
			h = o
		}
	}
	fk := huddle.NewFake(nil, t.Errorf)
	t.Cleanup(fk.Close)
	in.Client, in.SelfID = fk.Caller(), huddle.FakeSelfUser
	t.Cleanup(in.Close)
	in.Start(w.dm)
	w.until("the huddle", 30*time.Second, func() bool {
		s := in.Session()
		return s != nil && s.State().Phase == huddle.Connected
	})
	a.ReleaseHuddles(w.teams)
	w.settle(300 * time.Millisecond)
	if h.Core() != w.teams || !in.Active() {
		t.Fatal("the huddle that was on lost its workspace")
	}
	in.Leave()
	w.until("the workspace to be let go", 20*time.Second, func() bool { return h.Core() == nil })
}
