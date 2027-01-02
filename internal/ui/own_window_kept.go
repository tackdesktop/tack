package ui

import (
	"cmp"
	"image"
	"reflect"
	"slices"

	"gioui.org/app"
	"gioui.org/unit"
)

// The conversations' own windows open again with their workspace, where they were, as
// Slack's child windows do (window-restoration): after the app starts again, updated or
// not, and when the workspace comes back to the front.

// ownPlace is one window as ui.json keeps it.
type ownPlace struct {
	Route  string   `json:"route"`
	Bounds *winRect `json:"bounds,omitempty"` // the screen's units, where Gio places windows
	W      int      `json:"w,omitempty"`      // dp, where it doesn't
	H      int      `json:"h,omitempty"`
}

// ownCascade is how far a window opens from the last one, each way.
const ownCascade = 28

// place is w as ui.json keeps it.
func (w *ownWindow) place() (p ownPlace) {
	w.a.inWindow(w, func() {
		r := w.a.router.Current()
		if s := &w.a.secondary; w.thread && s.kind == secThread {
			r = Route("c/" + s.channel + "/t/" + s.ts)
		} else if r.Channel() != "" {
			r = Route("c/" + r.Channel()) // not at a message: that was for then
		}
		p.Route = string(r)
	})
	p.W, p.H = w.size.X, w.size.Y
	if !w.bounds.Empty() {
		p.Bounds = winRectOf(w.bounds)
	}
	return p
}

// keepOwnWindows has ui.json know the workspace's windows as they are now. The app
// closing them, with the session or itself, changes nothing in it.
func (a *App) keepOwnWindows() {
	if a.data == nil || a.ownsGoing || a.quitting.Load() {
		return
	}
	key := WorkspaceKey(a.data.core)
	if key == "" {
		return
	}
	var ps []ownPlace
	for _, w := range a.owns {
		if w.data == a.data {
			ps = append(ps, w.place())
		}
	}
	if reflect.DeepEqual(ps, a.prefs.OwnWindows[key]) || len(ps) == 0 && len(a.prefs.OwnWindows[key]) == 0 {
		return
	}
	if a.prefs.OwnWindows == nil {
		a.prefs.OwnWindows = map[string][]ownPlace{}
	}
	if a.prefs.OwnWindows[key] = ps; len(ps) == 0 {
		delete(a.prefs.OwnWindows, key)
	}
	a.savePrefsSoon()
}

// reopenOwnWindows opens the windows b's workspace had.
func (a *App) reopenOwnWindows(b *backend) {
	if a.data != b || len(a.owns) > 0 {
		return
	}
	for _, p := range slices.Clone(a.prefs.OwnWindows[WorkspaceKey(b.core)]) {
		r := Route(p.Route)
		if ch := r.Channel(); ch == "" || a.model().conv(ch) == nil && b.resolved(ch) == nil {
			continue // not in it any more
		}
		a.openOwn(r, &p)
	}
}

// shutWindow is a window somebody closed, and of which workspace it was.
type shutWindow struct {
	of string
	ownPlace
}

const ownShutMost = 10

// reopenShutWindow opens again, where it was, the last window of this workspace that was
// closed (Slack's "Reopen last closed window").
func (a *App) reopenShutWindow() {
	if a.data == nil || !a.CanOpenWindow() {
		return
	}
	of := WorkspaceKey(a.data.core)
	for i := len(a.ownShut) - 1; i >= 0; i-- {
		p := a.ownShut[i]
		if p.of != of {
			continue
		}
		a.ownShut = slices.Delete(a.ownShut, i, i+1)
		r := Route(p.Route)
		if ch := r.Channel(); ch == "" || a.model().conv(ch) == nil && a.data.resolved(ch) == nil {
			continue // not in it any more
		}
		if len(a.owns) >= ownMost || slices.ContainsFunc(a.owns, func(w *ownWindow) bool { return w.data == a.data && w.shows(r) }) {
			a.OpenInWindow(p.Route)
		} else {
			a.openOwn(r, &p.ownPlace)
		}
		return
	}
}

// ownSize is the size a new window for a thread, or not, opens with (dp; sCTs).
func (a *App) ownSize(thread bool) (sz, least image.Point) {
	var main image.Point
	px := float32(1)
	a.inWindow(nil, func() {
		main = a.winSize
		if f := a.pxPerDp / a.zoomFactor(); f > 0 {
			px = f
		}
	})
	if main == (image.Point{}) { // not drawn yet
		main, px = image.Pt(1200, 800), 1
	}
	zoom := a.zoomFactor()
	least = image.Pt(int(ownMinW*zoom+.5), int(ownMinH*zoom+.5))
	sz = image.Pt(a.prefs.OwnWindowW, a.prefs.OwnWindowH)
	if sz.X <= 0 || sz.Y <= 0 {
		sz = image.Pt(int(float32(main.X)/px*.8+.5), int(float32(main.Y)/px*.9+.5))
		if thread {
			sz.X = least.X
		}
	}
	return image.Pt(max(sz.X, least.X), max(sz.Y, least.Y)), least
}

// options are w's as it opens: at p, where it was, or a little off last, the last one
// opened or the main one.
// Not under the frame lock: the displays are asked for on AppKit's main thread.
func (w *ownWindow) options(sz, least image.Point, p *ownPlace, last image.Rectangle) []app.Option {
	if p != nil && p.W > 0 && p.H > 0 {
		sz = image.Pt(max(p.W, least.X), max(p.H, least.Y))
	}
	opts := []app.Option{
		app.Title(AppName), app.Size(unit.Dp(sz.X), unit.Dp(sz.Y)), app.MinSize(unit.Dp(least.X), unit.Dp(least.Y)),
	}
	opts = append(opts, ownWindowChrome()...)
	var at image.Rectangle
	switch {
	case p != nil && p.Bounds != nil:
		at = p.Bounds.rect()
	case last.Empty():
		return opts
	}
	ds := listDisplays()
	if len(ds) == 0 {
		return opts
	}
	if at.Empty() {
		px := cmp.Or(displayMatching(last, ds).Scale, 1)
		by := func(p image.Point) image.Point {
			return image.Pt(int(float32(p.X)*px+.5), int(float32(p.Y)*px+.5))
		}
		at.Min = last.Min.Add(by(image.Pt(ownCascade, ownCascade)))
		at.Max = at.Min.Add(by(sz))
	}
	return append(opts, app.Bounds(validateWindowBounds(at, ds)))
}
