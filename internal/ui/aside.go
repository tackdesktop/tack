package ui

import (
	"maps"

	"github.com/some-du6e/clack/internal/core"
)

// A dialog is its workspace's. Another one can come in front with it open (a click on a
// notification, or on Go to in a huddle), and there it would act on what isn't its. It is
// there again when its workspace is, as with Slack's, which has a page for each.

// aside is what a workspace that is behind left: its dialogs, its sidebar as it was (what it
// was filtered by, the conversations picked to organize, where it was), and its focus mode.
type aside struct {
	open    []Overlay
	panes   []string
	singles map[string]Overlay
	prefs   *prefsModal
	sidebar sidebarState
	focus   *focusMode
}

// setAside takes what is c's from the window, as it goes behind. Menus and peeks close, and
// what is the app's (the question about an update, the actions under way) stays.
func (a *App) setAside(c *core.App) {
	a.hover.ctl.Close()
	a.toast = toastState{}
	d := &aside{singles: map[string]Overlay{}}
	var stay []Overlay
	var panes []string
	for i, o := range a.overlays {
		pane := ""
		if i < len(a.overlayPane) {
			pane = a.overlayPane[i]
		}
		switch {
		case o.Dismissed():
		case passing(o): // before the ones that draw nothing, as a list that is loading
			if x, ok := o.(dismisser); ok {
				x.Dismiss()
			}
		case invisible(o) || a.update.dialog.open() && o == Overlay(a.update.dialog.modal):
			stay, panes = append(stay, o), append(panes, pane)
		default:
			d.open, d.panes = append(d.open, o), append(d.panes, pane)
		}
	}
	a.overlays, a.overlayPane = stay, panes
	for key, o := range a.singles {
		if o != nil && !a.overlayUp(o) {
			d.singles[key] = o
			delete(a.singles, key)
		}
	}
	d.prefs, a.prefsDlg = a.prefsDlg, nil
	if f := focusModes[a]; f != nil {
		if f.fade.active {
			a.th.C, f.fade.active = f.fade.to, false
		}
		d.focus = f
	}
	d.sidebar = a.sidebar
	d.sidebar.forget()
	maps.DeleteFunc(a.bgs.aside, func(c *core.App, _ *aside) bool { return c.Released() })
	if a.bgs.aside == nil {
		a.bgs.aside = map[*core.App]*aside{}
	}
	a.bgs.aside[c] = d
}

// passing is a menu or a peek, which goes with a click outside it.
func passing(o Overlay) bool {
	p, ok := o.(interface{ Passing() bool })
	return ok && p.Passing() || peeking(o)
}

// takeBack opens what c had open, as it comes in front.
func (a *App) takeBack(c *core.App) {
	d := a.bgs.aside[c]
	if d == nil {
		return
	}
	delete(a.bgs.aside, c)
	for len(a.overlayPane) < len(a.overlays) {
		a.overlayPane = append(a.overlayPane, "")
	}
	a.overlays, a.overlayPane = append(a.overlays, d.open...), append(a.overlayPane[:len(a.overlays)], d.panes...)
	for key, o := range d.singles {
		a.setSingle(key, o)
	}
	a.prefsDlg = d.prefs
	a.sidebar = d.sidebar.in(a.sidebar)
	if d.focus != nil {
		focusModes[a] = d.focus
	}
	a.Invalidate()
}

// WhenInFront runs f, which is what came of something asked of c, with c's workspace in the
// window: at once when it is, else when it is back. Where another is in front it would open a
// conversation of c's there, or ask the other for it. Nothing comes of a session that ended,
// but where its workspace connects again, with the same dialogs open. UI goroutine.
func (a *App) WhenInFront(c *core.App, f func()) {
	switch {
	case c == nil || c == a.Core():
		f()
	case c.Released():
		if a.data == nil && a.login == nil || a.openWorkspaceIs(c.C.Creds) {
			f()
		}
	default:
		if a.bgs.later == nil {
			a.bgs.later = map[*core.App][]func(){}
		}
		a.bgs.later[c] = append(a.bgs.later[c], f)
	}
}

// postTo is Post of what came of something asked of c (any goroutine).
func (a *App) postTo(c *core.App, f func()) {
	a.Post(func() { a.WhenInFront(c, f) })
}

// runLater runs what waited for c, which is in front and has its conversations.
func (a *App) runLater(c *core.App) {
	maps.DeleteFunc(a.bgs.later, func(c *core.App, _ []func()) bool { return c.Released() })
	fs := a.bgs.later[c]
	if len(fs) == 0 {
		return
	}
	delete(a.bgs.later, c)
	if a.router.Current() == "" {
		a.openDefault()
	}
	for _, f := range fs {
		f()
	}
}

// forget lets go of what the rows were made from, which is made again.
func (s *sidebarState) forget() {
	s.builtFor, s.rows, s.propRows, s.shown, s.shownFrom = -1, nil, nil, nil, nil
	s.hudOf, s.drafts, s.drag = nil, nil, sbDrag{}
	s.kb.rowOff, s.kb.order = nil, nil
	s.filter.fetching = false // what it asks for ends with another in front
}

// in is s in the window that now is, whose width and place aren't the workspace's.
func (s sidebarState) in(now sidebarState) sidebarState {
	s.width, s.sbWidthState, s.hidden, s.hover = now.width, now.sbWidthState, now.hidden, now.hover
	s.origin, s.listTop = now.origin, now.listTop
	return s
}

// dialogsAside is whether a workspace that is behind has a dialog open.
func (a *App) dialogsAside() bool {
	for c, d := range a.bgs.aside {
		if len(d.open) > 0 && !c.Released() {
			return true
		}
	}
	return false
}
