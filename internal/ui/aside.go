package ui

import (
	"maps"

	"github.com/some-du6e/clack/internal/core"
)

// A dialog is its workspace's. Another one can come in front with it open (a click on a
// notification, or on Go to in a huddle), and there it would act on what isn't its. It is
// there again when its workspace is, as with Slack's, which has a page for each.

// aside is what a workspace that is behind left: its dialogs, and how its focus mode was.
type aside struct {
	open    []Overlay
	panes   []string
	singles map[string]Overlay
	prefs   *prefsModal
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
		case invisible(o) || a.update.dialog.open() && o == Overlay(a.update.dialog.modal):
			stay, panes = append(stay, o), append(panes, pane)
		case passing(o):
			if x, ok := o.(dismisser); ok {
				x.Dismiss()
			}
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
		delete(focusModes, a)
	}
	delete(railStatusTabs, a)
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
	if d.focus != nil {
		focusModes[a] = d.focus
	}
	a.Invalidate()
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
