package ui

import (
	"maps"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/ui/popups"
)

// A dialog is its workspace's. Another one can come in front with it open (a click on a
// notification, or on Go to in a huddle), and there it would act on what isn't its. It is
// there again when its workspace is, as with Slack's, which has a page for each.

// dialogs are the ones a workspace that is behind left open.
type dialogs struct {
	open    []Overlay
	panes   []string
	singles map[string]Overlay
	prefs   *prefsModal
}

// leaveDialogs takes c's from the window, as it goes behind. Menus and peeks close, and what
// is the app's (the question about an update, the actions under way) stays.
func (a *App) leaveDialogs(c *core.App) {
	a.hover.ctl.Close()
	a.toast = toastState{}
	d := &dialogs{singles: map[string]Overlay{}}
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
	maps.DeleteFunc(a.bgs.dialogs, func(c *core.App, _ *dialogs) bool { return c.Released() })
	if len(d.open) == 0 {
		return
	}
	if a.bgs.dialogs == nil {
		a.bgs.dialogs = map[*core.App]*dialogs{}
	}
	a.bgs.dialogs[c] = d
}

// passing is a menu, a peek or a search, which goes with a click outside it.
func passing(o Overlay) bool {
	switch o.(type) {
	case *popups.Menu, *popups.SearchPopover:
		return true
	}
	return peeking(o)
}

// takeDialogs opens what c had open, as it comes in front.
func (a *App) takeDialogs(c *core.App) {
	d := a.bgs.dialogs[c]
	if d == nil {
		return
	}
	delete(a.bgs.dialogs, c)
	for len(a.overlayPane) < len(a.overlays) {
		a.overlayPane = append(a.overlayPane, "")
	}
	a.overlays, a.overlayPane = append(a.overlays, d.open...), append(a.overlayPane[:len(a.overlays)], d.panes...)
	for key, o := range d.singles {
		a.setSingle(key, o)
	}
	a.prefsDlg = d.prefs
	a.Invalidate()
}
