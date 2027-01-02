package ui

import (
	"image"
	"slices"
	"strings"
	"sync"
	"time"

	"gioui.org/app"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"

	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/aloud"
	"github.com/some-du6e/clack/internal/ui/composer"
	"github.com/some-du6e/clack/internal/ui/messages"
	"github.com/some-du6e/clack/internal/ui/popups"
	"github.com/some-du6e/clack/internal/ui/shortcut"
	"github.com/some-du6e/clack/internal/ui/slackc"
	"github.com/some-du6e/clack/internal/ui/tabstops"
	"github.com/some-du6e/clack/internal/ui/theme"
	"github.com/some-du6e/clack/internal/ui/videoplayer"
)

// Conversations in windows of their own, Slack's child windows: "Open in new window"
// (client-boot-render openViewInChildWindow; client-boot-shared sCTs the size, EYjN the
// least one, O3eD the one already open). A conversation or a thread that has a window
// gets it brought forward. A new one opens at the size the last one had or, the first
// time, at .8 of the main window's width (a thread, at its column's) and .9 of its
// height; under 785 the side column takes the conversation's place.
//
// A window has all the main window's panel has: a route with its history, a side column,
// its conversations, menus, a toast, a focus. The App's fields hold those of the window
// being drawn or acted on (inWindow), as inPane does with the split view's, so what draws
// a conversation draws it in any of them. It all happens under slackc's frame lock.

const (
	ownMinW, ownMinH = 380, 400
	ownColumnsFrom   = 785
	ownInset         = 4
	ownMost          = messages.Windows - messages.HuddleWindow - 1
)

// windowFace is what each window keeps of the App's fields.
type windowFace struct {
	claims    shortcut.Claims
	pane      paneState
	split     splitState
	router    router
	secondary secondaryState
	views     map[Route]View
	viewOrder []Route
	body      bodyDraw

	searchQuery                                 string
	primaryOrigin, secondaryOrigin, panelOrigin image.Point
	pvOrigin, vbOrigin, tpOrigin                originTracker
	chBodyW                                     int
	winSize, ptrWin, frameOrg                   image.Point
	ptrOK                                       bool
	ptrBtns                                     pointer.Buttons
	pxPerDp                                     float32
	winMode                                     app.WindowMode
	frameNow, prevNow                           time.Time

	overlays      []Overlay
	overlayLayers map[Overlay]*shellLayer
	overlayPane   []string
	singles       map[string]Overlay
	prefsDlg      *prefsModal
	toast         toastState
	hover         profileHover
	drop          dropState
	folderDrops   map[string]*folderDrop
	vids          *videoplayer.Controller
	vidTips       map[any]*popups.TipState
	keys          *shortcuts

	paneName                             string
	navSrc                               navSource
	clickMods                            key.Modifiers
	focused                              bool
	attLost                              uint64
	secFocused, splitFocus, actPaneFocus bool
	threadFocus                          threadFocusState
	shownConvos                          shownConvos
	nav                                  sectionNav
	kbMode, kbShows, ringDone            bool
	kbRelated                            kbRelated
	kbFocus                              event.Tag
	ringAt                               image.Rectangle
	chTabPicked                          map[string]bool
}

func trade[T any](a, b *T) { *a, *b = *b, *a }

// swapFace exchanges the App's fields with f's.
func (a *App) swapFace(f *windowFace) {
	a.swapPane(&f.pane)
	trade(&a.split, &f.split)
	trade(&a.router, &f.router)
	trade(&a.secondary, &f.secondary)
	trade(&a.views, &f.views)
	trade(&a.viewOrder, &f.viewOrder)
	trade(&a.body, &f.body)
	trade(&a.searchQuery, &f.searchQuery)
	trade(&a.primaryOrigin, &f.primaryOrigin)
	trade(&a.secondaryOrigin, &f.secondaryOrigin)
	trade(&a.panelOrigin, &f.panelOrigin)
	trade(&a.pvOrigin, &f.pvOrigin)
	trade(&a.vbOrigin, &f.vbOrigin)
	trade(&a.tpOrigin, &f.tpOrigin)
	trade(&a.chBodyW, &f.chBodyW)
	trade(&a.winSize, &f.winSize)
	trade(&a.ptrWin, &f.ptrWin)
	trade(&a.frameOrg, &f.frameOrg)
	trade(&a.ptrOK, &f.ptrOK)
	trade(&a.ptrBtns, &f.ptrBtns)
	trade(&a.pxPerDp, &f.pxPerDp)
	trade(&a.winMode, &f.winMode)
	trade(&a.frameNow, &f.frameNow)
	trade(&a.prevNow, &f.prevNow)
	trade(&a.overlays, &f.overlays)
	trade(&a.overlayLayers, &f.overlayLayers)
	trade(&a.overlayPane, &f.overlayPane)
	trade(&a.singles, &f.singles)
	trade(&a.prefsDlg, &f.prefsDlg)
	trade(&a.toast, &f.toast)
	trade(&a.hover, &f.hover)
	trade(&a.drop, &f.drop)
	trade(&a.folderDrops, &f.folderDrops)
	trade(&a.vids, &f.vids)
	trade(&a.vidTips, &f.vidTips)
	trade(&a.keys, &f.keys)
	trade(&a.pane, &f.paneName)
	trade(&a.navSrc, &f.navSrc)
	trade(&a.clickMods, &f.clickMods)
	trade(&a.focused, &f.focused)
	trade(&a.attLost, &f.attLost)
	trade(&a.secFocused, &f.secFocused)
	trade(&a.splitFocus, &f.splitFocus)
	trade(&a.actPaneFocus, &f.actPaneFocus)
	trade(&a.threadFocus, &f.threadFocus)
	trade(&a.shownConvos, &f.shownConvos)
	trade(&a.nav, &f.nav)
	trade(&a.kbMode, &f.kbMode)
	trade(&a.kbShows, &f.kbShows)
	trade(&a.ringDone, &f.ringDone)
	shortcut.Trade(&f.claims)
	trade(&a.kbRelated, &f.kbRelated)
	trade(&a.kbFocus, &f.kbFocus)
	trade(&a.ringAt, &f.ringAt)
	trade(&a.chTabPicked, &f.chTabPicked)
}

// ownWindow is one of them.
type ownWindow struct {
	a      *App
	id     int // messages' number for it
	host   *ownHost
	data   *backend // the session it shows
	thread bool     // opened for a thread, which fills it
	face   windowFace

	title, titled string      // the one it should have, and has
	size          image.Point // dp
	bounds        image.Rectangle
	opening       func() []app.Option
	left          Route // what it showed as its workspace went behind, which opens it again
	patch         slackc.SubWindow
	calls         windowCalls

	mu     sync.Mutex
	w      *app.Window
	closed bool
}

// name tells its lists from the other windows' (messages' container).
func (w *ownWindow) name() string { return "window" + itoa(w.id) }

// inWindow runs f with the App's fields holding w's (nil: the main window's).
func (a *App) inWindow(w *ownWindow, f func()) {
	if a.own == w {
		f()
		return
	}
	prev := a.own
	a.faceOf(w)
	defer a.faceOf(prev)
	f()
}

func (a *App) faceOf(w *ownWindow) {
	if a.own != nil {
		a.swapFace(&a.own.face)
	}
	if a.own = w; w != nil {
		a.swapFace(&w.face)
	}
}

// here runs what was begun in this window in it, later, from the same place of it: the
// split view, the pane beside, a menu. Where the window is gone by then, in the one that is
// open again in its place (the workspace went behind and is back), or else in the main one.
func (a *App) here() func(f func()) {
	begun, pane, from := a.own, a.pane, a.navSrc
	return func(f func()) {
		w, src := begun, from
		if w != nil && !slices.Contains(a.owns, w) {
			if w = a.inPlaceOf(w); w == nil {
				src = srcPrimary
			}
		}
		a.inWindow(w, func() {
			at := pane
			if at == paneSplit && !a.splitOpen() {
				at = ""
			}
			was := a.navSrc
			a.navSrc = src
			defer func() { a.navSrc = was }()
			a.inPane(at, f)
		})
	}
}

// inPlaceOf is the window that shows what w did as its workspace went behind, nil for none.
func (a *App) inPlaceOf(w *ownWindow) *ownWindow {
	if w.left == "" || w.data == nil {
		return nil
	}
	for _, o := range a.owns {
		if o.data != nil && WorkspaceKey(o.data.core) == WorkspaceKey(w.data.core) && o.shows(w.left) {
			return o
		}
	}
	return nil
}

// Here is here for what the feature packages begin (popups.Here).
func (a *App) Here() func(f func()) { return a.here() }

// inEveryWindow runs f in the main window and in each of the others.
func (a *App) inEveryWindow(f func()) {
	a.inWindow(nil, f)
	for _, w := range a.owns {
		a.inWindow(w, f)
	}
}

// inSomeWindow reports whether f says so in the main window or in another.
func (a *App) inSomeWindow(f func() bool) bool {
	if f() {
		return true
	}
	yes := false
	for _, w := range a.owns {
		a.inWindow(w, func() { yes = yes || f() })
	}
	return yes
}

// shows reports whether r is what the window is for now.
func (w *ownWindow) shows(r Route) bool {
	yes := false
	w.a.inWindow(w, func() {
		at := w.a.router.Current()
		if r.Thread() != "" || w.thread {
			ch, ts := w.a.threadShown()
			yes = w.thread && ch == r.Channel() && ts == r.Thread()
			return
		}
		yes = at.Channel() == r.Channel()
	})
	return yes
}

// threadShown is the thread of a window opened for one: a profile may be over it.
func (a *App) threadShown() (ch, ts string) {
	for s := &a.secondary; s != nil; s = s.prev {
		if s.kind == secThread {
			return s.channel, s.ts
		}
	}
	r := a.router.Current()
	return r.Channel(), r.Thread()
}

// CanOpenWindow is popups.Windower: Slack's simplified layout has one window.
func (a *App) CanOpenWindow() bool { return !a.bbmOn() && !a.inert }

// SameWindow is whether the window that is being laid out then is the one that is now, or
// that one has closed.
func (a *App) SameWindow() func() bool {
	w := a.own
	return func() bool { return a.own == w || w != nil && w.isShut() }
}

// InOwnWindow is popups.Windower.
func (a *App) InOwnWindow() bool { return a.own != nil }

// OpenInMain is popups.Windower: route in the main window, which comes forward.
func (a *App) OpenInMain(route string) {
	a.goIn(nil, route)
	a.Raise()
}

// goIn has w (nil: the main window) go to route. The click that asked for it is done with:
// its ⌘ would ask for a window again.
func (a *App) goIn(w *ownWindow, route string) {
	a.WithClickMods(0, func() { a.inWindow(w, func() { a.Navigate(route) }) })
}

var _ popups.Windower = (*App)(nil)

// OpenInWindow opens route, a conversation, a message in one or a thread, in a window of
// its own, or brings forward the one it has.
func (a *App) OpenInWindow(route string) {
	r := Route(route)
	if r.Channel() == "" || a.data == nil || !a.CanOpenWindow() {
		return
	}
	for _, w := range a.owns {
		if w.data == a.data && w.shows(r) {
			if r.Message() != "" {
				a.goIn(w, route)
			}
			w.raise()
			w.invalidate()
			return
		}
	}
	if len(a.owns) >= ownMost { // the one open for the longest shows it
		w := a.owns[0]
		w.thread = r.Thread() != ""
		a.setOwns(append(slices.Clone(a.owns[1:]), w))
		a.goIn(w, route)
		w.raise()
		w.invalidate()
		return
	}
	a.openOwn(r, nil)
}

// openOwn opens a window for r; p is where it was, for one that opens again.
func (a *App) openOwn(r Route, p *ownPlace) {
	id := messages.HuddleWindow + 1
	for slices.ContainsFunc(a.owns, func(w *ownWindow) bool { return w.id == id }) {
		id++
	}
	if id >= messages.Windows {
		return
	}
	var last image.Rectangle
	if m := a.prefs.MainWindow; m != nil && m.Bounds != nil {
		last = m.Bounds.rect()
	}
	for _, w := range a.owns {
		if !w.bounds.Empty() {
			last = w.bounds
		}
	}
	w := a.newOwnWindow(r, id)
	sz, least := a.ownSize(w.thread)
	w.opening = func() []app.Option { return w.options(sz, least, p, last) }
	openOwnWindow(w)
	a.keepOwnWindows()
}

// setOwns is the windows there are. ws is a slice of its own: other goroutines read it.
func (a *App) setOwns(ws []*ownWindow) {
	a.owns = ws
	a.ownLive.Store(&ws)
}

// openOwnWindow runs the window; tests draw it themselves.
var openOwnWindow func(*ownWindow)

func init() { openOwnWindow = func(w *ownWindow) { go w.run() } }

// newOwnWindow makes r's window, its first view mounted.
func (a *App) newOwnWindow(r Route, id int) *ownWindow {
	w := &ownWindow{a: a, id: id, data: a.data, thread: r.Thread() != ""}
	w.host = &ownHost{App: a, w: w}
	w.face.views = map[Route]View{}
	w.face.keys = ownShortcuts(a.mainKeys())
	w.face.secondary.width = a.secondary.width
	w.face.winSize, w.face.pxPerDp = a.winSize, a.pxPerDp
	w.patch.SetWake(w.invalidate)
	a.setOwns(append(slices.Clone(a.owns), w))
	a.inWindow(w, func() {
		a.router.Push(r)
		a.afterRoute("", r)
	})
	return w
}

func (a *App) mainKeys() (k *shortcuts) {
	a.inWindow(nil, func() { k = a.keys })
	return k
}

func (w *ownWindow) window() *app.Window {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.w
}

// invalidate asks for a frame, from any goroutine. Never inline: see App.Invalidate.
func (w *ownWindow) invalidate() {
	if h := ownInvalidateHook; h != nil {
		h(w)
	}
	if ww := w.window(); ww != nil {
		go ww.Invalidate()
	}
}

// ownInvalidateHook, when set, sees every invalidate, and ownEventHook every event of a
// real window (tests).
var (
	ownInvalidateHook func(*ownWindow)
	ownEventHook      func(*ownWindow, event.Event)
)

func (w *ownWindow) raise() {
	w.tell(func(ww *app.Window) { ww.Perform(system.ActionRaise) })
}

// shut closes the window, from any goroutine (its DestroyEvent does the rest).
func (w *ownWindow) shut() {
	w.mu.Lock()
	again := w.closed
	w.closed = true
	w.mu.Unlock()
	if !again {
		w.tell(func(ww *app.Window) { ww.Perform(system.ActionClose) })
	}
}

func (w *ownWindow) isShut() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.closed
}

// run is the window's event loop.
func (w *ownWindow) run() {
	a := w.a
	ww := new(app.Window)
	ww.Option(w.opening()...)
	w.mu.Lock()
	w.w = ww
	closed := w.closed
	w.mu.Unlock()
	if closed { // before it was open
		slackc.LockFrame()
		a.ownGone(w)
		slackc.UnlockFrame()
		return
	}
	var ops op.Ops
	for {
		ev := ww.Event()
		if h := ownEventHook; h != nil {
			h(w, ev)
		}
		switch e := ev.(type) {
		case app.ConfigEvent:
			slackc.LockFrame()
			w.configured(e.Config)
			slackc.UnlockFrame()
		case app.FileDropEvent:
			slackc.LockFrame()
			a.inWindow(w, func() { a.fileDrop(e) })
			slackc.UnlockFrame()
			w.invalidate()
		case app.DestroyEvent:
			w.mu.Lock()
			w.w = nil
			w.mu.Unlock()
			slackc.LockFrame()
			a.ownGone(w)
			slackc.UnlockFrame()
			a.Invalidate()
			return
		case app.FrameEvent:
			w.frame(e, &ops)
			e.Frame(&ops)
		}
		w.calls.run(ww)
	}
}

// configured takes the window's focus and place as a ConfigEvent has them.
func (w *ownWindow) configured(c app.Config) {
	a := w.a
	if b := c.Bounds(); !b.Empty() && c.Mode == app.Windowed && b != w.bounds {
		w.bounds = b
		a.keepOwnWindows()
	}
	a.inWindow(w, func() {
		a.winMode = c.Mode
		if c.Focused {
			a.focused = true
			a.tickle("focus")
		} else {
			a.loseFocus()
		}
	})
	a.Invalidate() // the menu bar is about the window in front
}

// ownGone lets go of all w kept: its drafts are saved.
func (a *App) ownGone(w *ownWindow) {
	i := slices.Index(a.owns, w)
	if i < 0 {
		return
	}
	w.mu.Lock()
	w.closed = true // by its own button nobody had said so
	w.mu.Unlock()
	a.inWindow(w, func() {
		for _, o := range slices.Backward(slices.Clone(a.overlays)) { // what they hold goes too: a microphone, a file going up
			if !o.Dismissed() && !invisible(o) {
				shutOverlay(o)
			}
		}
		for _, c := range a.convos {
			if c.comp != nil {
				c.comp.Close()
			}
		}
		for _, v := range a.views {
			if l, ok := v.(interface{ PageLeft() }); ok {
				l.PageLeft()
			}
		}
		a.closeVideos()
	})
	if w.data != nil && !a.ownsGoing && !a.quitting.Load() {
		a.ownShut = append(a.ownShut, shutWindow{WorkspaceKey(w.data.core), w.place()})
		a.ownShut = a.ownShut[max(0, len(a.ownShut)-ownShutMost):]
	}
	a.setOwns(slices.Delete(slices.Clone(a.owns), i, i+1))
	if w.data != nil {
		messages.CloseBeside(w.data.core, w.id)
	}
	w.face = windowFace{}
	w.patch.Close()
	if w.size != (image.Point{}) {
		a.prefs.OwnWindowW, a.prefs.OwnWindowH = w.size.X, w.size.Y
		a.savePrefsSoon()
	}
	a.keepOwnWindows()
}

// closeOwnWindows closes them all, for the session they show goes: they are to open
// again with it.
func (a *App) closeOwnWindows() {
	a.keepOwnWindows()
	a.ownsGoing = true
	defer func() { a.ownsGoing = false }()
	for _, w := range slices.Clone(a.owns) {
		w.left = Route(w.place().Route)
		w.shut()
		a.ownGone(w)
	}
}

// frame lays out one frame of the window in ops.
func (w *ownWindow) frame(e app.FrameEvent, ops *op.Ops) {
	a := w.a
	slackc.LockFrame()
	defer slackc.UnlockFrame()
	w.draw(a.newContext(ops, e))
	if px := e.Metric.PxPerDp; px > 0 && w.face.winMode == app.Windowed {
		w.size = image.Pt(int(float32(e.Size.X)/px+.5), int(float32(e.Size.Y)/px+.5))
	}
	if t := w.title; t != "" && t != w.titled {
		w.titled = t
		w.tell(func(ww *app.Window) { ww.Option(app.Title(t)) })
	}
}

// draw lays the window out. Under the frame lock.
func (w *ownWindow) draw(gtx layout.Context) {
	a := w.a
	if a.th.Shaper == nil || !slices.Contains(a.owns, w) { // it is closing
		a.grad.layout(gtx, a.th.C.ChromeA, a.th.C.ChromeB)
		return
	}
	restore := w.patch.FrameBg(gtx, "p-multi_view_window", a.th.C.ChromeText, a.th.C.ChromeA)
	defer restore()
	a.inWindow(w, func() { a.ownFrame(gtx, w) })
}

// ownFrame is App.frame for w, whose fields the App holds.
func (a *App) ownFrame(gtx layout.Context, w *ownWindow) {
	sz := gtx.Constraints.Max
	a.pxPerDp, a.winSize = gtx.Metric.PxPerDp, sz
	a.prevNow, a.frameNow = a.frameNow, gtx.Now
	windowActive.Store(a.focused)
	a.dropZonesReset()
	tabstops.Reset()
	defer tabstops.Done()
	if v := a.vids; v != nil {
		v.BeginFrame()
		defer v.EndFrame()
	}
	a.keyboardModeFrame(gtx)
	a.readRootPointer(gtx)
	a.hoverBegin(gtx)
	a.keys.process(gtx, a)

	navH, inset := gtx.Dp(theme.TopNavH), gtx.Dp(ownInset)
	card := image.Rect(inset, navH, sz.X-inset, sz.Y-inset)
	rad := gtx.Dp(theme.PanelRadius)
	a.grad.draw(gtx, sz, image.Point{}, clip.Rect{Max: sz}.Op(), a.th.C.ChromeA, a.th.C.ChromeB)
	a.th.Chrome = true
	a.ownTopNav(gtx, w, sz.X, navH)
	a.th.Chrome = false
	a.primaryOrigin = card.Min
	if !a.th.Dark {
		theme.Shadow(gtx, card.Add(image.Pt(-gtx.Dp(2), -gtx.Dp(2))), rad, gtx.Dp(8), a.th.C.PanelShadow)
	}
	func() {
		rr := clip.UniformRRect(card, rad)
		defer rr.Push(gtx.Ops).Pop()
		theme.FillPanel(gtx, rr, a.th.C.Bg)
		atExact(gtx, card.Min, card.Size(), a.layoutPrimary)
	}()
	if b := a.th.C.WorkspaceBorder; b.A > 0 {
		theme.Border(gtx, card, rad, gtx.Dp(1), theme.Over(b, a.chromeBase(card.Min)))
	}

	a.ringFocus(gtx, false)
	a.layoutHoverCard(gtx)
	a.layoutOverlays(gtx)
	a.layoutHoverCardOver(gtx)
	a.layoutToast(gtx)
	a.ringFocus(gtx, true)
	a.rootPointer(gtx)
	a.navKeys(gtx)
	a.keys.processGlobal(gtx)
	a.threadFocusUnmount()
	a.releaseHidden(gtx)
	composer.KeepFocus(gtx)
	a.clickMods = 0
	w.title = a.windowTitle()
}

// ownTopNav is the window's title bar: the chrome, back and forward, and the title.
func (a *App) ownTopNav(gtx layout.Context, w *ownWindow, width, h int) {
	c := &a.th.C
	func() {
		defer clip.Rect{Max: image.Pt(width, h)}.Push(gtx.Ops).Pop()
		system.ActionInputOp(system.ActionMove).Add(gtx.Ops)
	}()
	b, gap := gtx.Dp(26), gtx.Dp(6)
	x := gtx.Dp(unit.Dp(ownNavStart))
	if a.winMode == app.Fullscreen {
		x = gtx.Dp(12)
	}
	for i, name := range []string{"back", "forward"} {
		btn, col := a.clicks.get("nav."+name), c.ChromeText
		off := i == 0 && !a.router.CanBack() || i == 1 && !a.router.CanForward()
		org := image.Pt(x, (h-b)/2)
		if off {
			col = theme.Over(theme.WithAlpha(col, 0x73), a.chromeBase(org.Add(image.Pt(b/2, b/2))))
		}
		at(gtx, org, image.Pt(b, b), func(gtx layout.Context) layout.Dimensions {
			d := a.chromeButtonHover(gtx, org, btn, name, 26, 20, col, 4, !off)
			aloud.Hint(gtx.Ops, d.Size, i18n.L([]string{"Back in history", "Forward in history"}[i]))
			return d
		})
		if clicked(btn) && !off {
			a.navigate([]int{-1, 1}[i])
		}
		x += b + gap
	}
	top := &a.nav.top
	top.Begin()
	top.Add(a.clicks.get("nav.back"))
	top.Add(a.clicks.get("nav.forward"))
	top.End()
	m := op.Record(gtx.Ops)
	tg := gtx
	x += gtx.Dp(8)
	tg.Constraints = layout.Constraints{Max: image.Pt(max(0, width-x-gtx.Dp(12)), h)}
	d := a.th.Label(tg, 13, theme.Bold, theme.WithAlpha(c.ChromeText, 0xcc), a.ownTitle())
	call := m.Stop()
	place(gtx, call, image.Pt(max((width-d.Size.X)/2, x), (h-d.Size.Y)/2)) // in the middle, where it clears the arrows
}

// ownTitle is the conversation's name, and for a thread whose it is.
func (a *App) ownTitle() string {
	t := a.windowTitle()
	if n := strings.LastIndex(t, " - "+a.teamName()); n > 0 {
		t = t[:n]
	}
	return t
}

// ownHost is the Host of w's lists and composers: what they ask for later happens in
// their window.
type ownHost struct {
	*App
	w *ownWindow
}

func (h *ownHost) in(f func()) {
	a, w := h.App, h.w
	if !slices.Contains(a.owns, w) {
		w = nil // it closed
	}
	a.inWindow(w, f)
}

// Here is popups.Here's: w, whichever window asks.
func (h *ownHost) Here() func(f func()) { return h.in }

// WindowID is messages.BesideHost.
func (h *ownHost) WindowID() int { return h.w.id }

func (h *ownHost) Invalidate() { h.w.invalidate() }

func (h *ownHost) Post(f func()) { h.App.Post(func() { h.in(f) }) }

func (h *ownHost) ShowOverlay(o Overlay) { h.in(func() { h.App.ShowOverlay(o) }) }

func (h *ownHost) Navigate(route string) { h.in(func() { h.App.Navigate(route) }) }

func (h *ownHost) OpenThread(ch, ts string) { h.in(func() { h.App.OpenThread(ch, ts) }) }

func (h *ownHost) CloseSecondary() { h.in(h.App.CloseSecondary) }

func (h *ownHost) Toast(text string) { h.in(func() { h.App.Toast(text) }) }

// afterOwnRoute is afterRoute in a window of a conversation's own: what it does to this
// window, and none of what the sidebar, the recents or the next start go by.
func (a *App) afterOwnRoute(prev, r Route) {
	if old, ok := a.views[prev].(interface{ PageLeft() }); ok && prev != r {
		old.PageLeft()
	}
	a.leavePageSecondary(r)
	ch := r.Channel()
	if prev.Channel() != ch && a.secondary.kind != secNone && a.secondary.channel != ch {
		a.secondary = secondaryState{width: a.secondary.width}
	}
	if a.own.thread && r.Thread() == "" {
		a.own.thread = false // it went on to a conversation
	}
	if ch != "" {
		if ts := r.Message(); ts != "" {
			if h, ok := a.convoFor(ch, "").list.(interface{ Highlight(string) }); ok {
				h.Highlight(ts)
			}
		} else if prev.Channel() != ch && !a.navHasStart {
			if e, ok := a.convoFor(ch, "").list.(interface{ Entered() }); ok {
				e.Entered()
			}
		}
		if ts := r.Thread(); ts != "" {
			a.OpenThread(ch, ts)
		}
		if a.data != nil {
			a.data.opened(ch)
		}
	}
	a.focusAfterNavigate(prev, r)
	a.keepOwnWindows()
	a.Invalidate()
}

// focusedOwn is the conversation's window with the focus.
func (a *App) focusedOwn() *ownWindow {
	for _, w := range a.owns {
		if w != a.own && w.face.focused || w == a.own && a.focused {
			return w
		}
	}
	return nil
}

// menuBarInMain runs a menu bar's command that is the main window's: picked with
// another in front, it comes forward.
func (a *App) menuBarInMain(f func()) {
	w := a.focusedOwn()
	f()
	if w != nil {
		a.Raise()
	}
}

// inFront runs f about the window in front, a conversation's own or the main one.
func (a *App) inFront(f func()) { a.inWindow(a.focusedOwn(), f) }

// listHost is the Host for what this window mounts, and its container's name.
func (a *App) listHost() (messages.Host, string) {
	if w := a.own; w != nil {
		return w.host, w.name()
	}
	return a, a.pane
}

// hostApp is the App behind a Host the ui root made.
func hostApp(h any) (*App, bool) {
	switch h := h.(type) {
	case *App:
		return h, true
	case *ownHost:
		return h.App, true
	}
	return nil, false
}

// ownShortcuts are the main window's shortcuts in a window of its own: the ones about
// the conversation act in it, the others in the main window, which comes forward (Slack
// gives its child windows a list of their own).
func ownShortcuts(main *shortcuts) *shortcuts {
	out := &shortcuts{}
	if main == nil {
		return out
	}
	for _, b := range main.list {
		switch b.desc {
		case "Search in conversation", "Jump to the first unread reply", "Toggle huddle", "Toggle the right pane",
			"Keyboard shortcuts", "Actual size", "Zoom", "Back", "Forward", "Close / mark as read":
		case "Move focus to the next section", "Move focus to the previous section":
		case "Toggle sidebar":
			continue
		case "Reopen last closed window": // and it is the one in front
			do := b.do
			b.do = func(a *App) { a.inWindow(nil, func() { do(a) }) }
		default:
			do := b.do
			b.do = func(a *App) {
				a.inWindow(nil, func() { do(a) })
				a.Raise()
			}
		}
		out.list = append(out.list, b)
	}
	out.list = append(out.list, keyBinding{name: "W", mods: shortcut.Mod(), desc: "Close window", over: overAny, do: func(a *App) {
		if a.own != nil {
			a.own.shut()
		}
	}})
	return out
}
