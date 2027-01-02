package ui

import (
	"image"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/taut"
	"github.com/some-du6e/clack/internal/ui/huddleui"
	"github.com/some-du6e/clack/internal/ui/messages"
	"github.com/some-du6e/clack/internal/ui/openurl"
	"github.com/some-du6e/clack/internal/ui/sharelink"
)

// Each workspace has its own huddles, as each has its own store in Slack's
// client, and there is one huddle, and one invite ringing, for all of them:
// someone calling on one rings with another in front, and the huddle you're in
// goes on, with its bar and its window, when you look at another.

// workspaceHuddles is one workspace's: its controller, and what the
// controller has for the window (huddleui.Host). The window is the App's;
// the workspace is its own, in front or not.
type workspaceHuddles struct {
	*App
	ctl  *huddleui.Controller
	key  string // WorkspaceKey, "" until the workspace is known; under hudSet.mu
	core atomic.Pointer[core.App]
	over atomic.Pointer[core.App] // the session that ended, in a huddle
}

// hudSet is every workspace's.
type hudSet struct {
	front *huddleui.Controller // of's; UI goroutine
	of    *core.App            // the workspace front was found for

	mu   sync.Mutex
	list []*workspaceHuddles
	all  atomic.Pointer[[]*huddleui.Controller] // the list's, for any goroutine
}

func (s *hudSet) controllers() []*huddleui.Controller {
	if l := s.all.Load(); l != nil {
		return *l
	}
	return nil
}

// huddles is the native huddle controller (internal/ui/huddleui) of the
// workspace in front: the header's huddle button, the sidebar's rows and the
// Huddles page. UI goroutine.
func (a *App) huddles() *huddleui.Controller {
	c := a.Core()
	if a.hud.front == nil || a.hud.of != c {
		a.hud.front, a.hud.of = a.huddlesOf(c), c
	}
	return a.hud.front
}

// huddlesOf is the controller of c's workspace (nil: of none yet). It lasts
// as long as the window: a workspace that is opened again finds its own. Any
// goroutine.
func (a *App) huddlesOf(c *core.App) *huddleui.Controller {
	key := WorkspaceKey(c)
	s := &a.hud
	s.mu.Lock()
	var h, unnamed *workspaceHuddles
	for _, o := range s.list {
		switch {
		case c != nil && o.core.Load() == c, key != "" && o.key == key:
			h = o
		case o.key == "":
			unnamed = o
		}
		if h != nil {
			break
		}
	}
	if h == nil {
		h = unnamed // made before anyone was signed in
	}
	again := false
	if h == nil {
		h = a.newHuddles()
		s.list = append(s.list, h)
		all := append(slices.Clone(s.controllers()), h.ctl)
		s.all.Store(&all)
	} else {
		was := h.core.Load()
		again = was != c && h.key != ""
	}
	h.core.Store(c)
	if key != "" {
		h.key = key
	}
	s.mu.Unlock()
	if again { // another session of the same workspace
		h.ctl.Renew()
	}
	return h.ctl
}

func (a *App) newHuddles() *workspaceHuddles {
	h := &workspaceHuddles{App: a}
	h.ctl = huddleui.New(h)
	if f := a.hudLine; f != nil {
		h.ctl.Tweak = func(o *huddle.Options) { o.Line, o.Listen = f, a.hudListen }
	}
	if s := a.opts.Service; s != nil {
		h.ctl.Assistant = s.ClaudeConv
	}
	h.ctl.Others = func() []*huddleui.Controller {
		return slices.DeleteFunc(slices.Clone(a.hud.controllers()), func(c *huddleui.Controller) bool { return c == h.ctl })
	}
	return h
}

// calling is the controller whose bar the window shows: the one of the huddle
// you're in, else of the invite that has no window, else the one in front. UI
// goroutine.
func (a *App) calling() *huddleui.Controller {
	front := a.huddles()
	if front.Active() {
		return front
	}
	card := front
	for _, c := range a.hud.controllers() {
		if c.Active() {
			return c
		}
		if c.CardUp() && !card.CardUp() {
			card = c
		}
	}
	return card
}

// inCall is the huddle you're in, of any workspace, nil for none. Any
// goroutine.
func (a *App) inCall() *huddle.Session {
	for _, c := range a.hud.controllers() {
		if s := c.Session(); s != nil {
			return s
		}
	}
	return nil
}

// BackgroundHuddle is a huddle event of a workspace that isn't in front
// (BGMonitor): someone calling there rings here. Any goroutine.
func (a *App) BackgroundHuddle(c *core.App, ev core.Event) {
	if c != nil && !a.inert {
		a.huddlesOf(c).Handle(ev)
	}
}

// ReleaseHuddles is the end of c, signed out or closed: what rings in it
// stops. A huddle that is on goes on, with the names it has, and lets c go
// when it ends (Invalidate). Any goroutine.
func (a *App) ReleaseHuddles(c *core.App) {
	a.hud.mu.Lock()
	i := slices.IndexFunc(a.hud.list, func(h *workspaceHuddles) bool { return c != nil && h.core.Load() == c })
	var h *workspaceHuddles
	if i >= 0 {
		h = a.hud.list[i]
	}
	a.hud.mu.Unlock()
	if h == nil {
		return
	}
	h.ctl.Release()
	h.over.Store(c)
	h.letGo()
}

// letGo drops the core of a session that ended, once no huddle needs it.
func (h *workspaceHuddles) letGo() {
	if c := h.over.Load(); c != nil && !h.ctl.Active() {
		h.core.CompareAndSwap(c, nil) // unless another session of the workspace has its place
		h.over.CompareAndSwap(c, nil)
	}
}

// Invalidate is also how the controller says that it changed.
func (h *workspaceHuddles) Invalidate() {
	if h.over.Load() != nil && !h.ctl.Active() {
		h.App.Post(h.letGo) // between frames: the huddle's window may be drawing its last
	}
	h.App.Invalidate()
}

// ---- the window, for a workspace that may not be in it ----

func (h *workspaceHuddles) Core() *core.App { return h.core.Load() }

// WhenInFront runs what came of something asked of the huddle's workspace at once: its window
// is open whichever is in front.
func (h *workspaceHuddles) WhenInFront(c *core.App, f func()) {
	if c == h.Core() {
		f()
		return
	}
	h.App.WhenInFront(c, f)
}

// inFront reports whether the window shows the workspace. Any goroutine.
func (h *workspaceHuddles) inFront() bool { return h.App.Core() == h.Core() }

// Taut is the plugins' runtime, which is of the workspace in front.
func (h *workspaceHuddles) Taut() *taut.Taut {
	if !h.inFront() {
		return nil
	}
	return h.App.Taut()
}

// there runs f with the workspace in front: at once when it is, else once the
// window has it. UI goroutine.
func (h *workspaceHuddles) there(f func()) {
	c := h.Core()
	if c == nil || h.inFront() {
		f()
		return
	}
	h.App.inWorkspace(BGActivation{Account: WorkspaceKey(c)}, f)
}

func (h *workspaceHuddles) Navigate(route string) { h.there(func() { h.App.Navigate(route) }) }

func (h *workspaceHuddles) OpenThread(channel, ts string) {
	h.there(func() { h.App.OpenThread(channel, ts) })
}

func (h *workspaceHuddles) OpenProfile(anchor image.Point, user string) {
	h.there(func() { h.App.OpenProfile(anchor, user) })
}

func (h *workspaceHuddles) OpenLightbox(img richtext.Image, m core.Message) {
	h.there(func() { h.App.OpenLightbox(img, m) })
}

// FollowLink is messages.LinkFollower's: only a link to something in the
// workspace brings it to the front.
func (h *workspaceHuddles) FollowLink(u string, openRoot bool) bool {
	if h.inFront() {
		return h.App.FollowLink(u, openRoot)
	}
	if c := h.Core(); c != nil && c.C != nil {
		own, handled := sharelink.In(c.C.Creds.Team, c.C.Creds.UserID, u)
		if handled {
			return true
		}
		u = own
	}
	if !sharelink.Own(u) && !isSlackScheme(u) && !core.IsSlackURL(u) {
		return false
	}
	h.there(func() {
		if !h.App.FollowLink(u, openRoot) {
			_ = openurl.Open(u)
		}
	})
	return true
}

var _ messages.LinkFollower = (*workspaceHuddles)(nil)

func (h *workspaceHuddles) NotifyActions(n huddleui.Notification) {
	c := h.Core() // now: it may be gone by then
	h.App.Post(func() { h.App.notifyActions(c, n) })
}

func (h *workspaceHuddles) WithdrawInvite(ch, call string) {
	c := h.Core()
	h.App.Post(func() { h.App.withdrawInvite(c, ch, call) })
}

// BackgroundStarted has what a workspace needs behind another: c's is up. Any
// goroutine.
func (a *App) BackgroundStarted(c *core.App) {
	if c != nil && c.NotSlack && !a.inert {
		go a.huddlesOf(c).ReadyRing()
	}
}
