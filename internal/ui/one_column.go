package ui

// A window too narrow for a conversation and the pane beside it shows one of them, as Slack
// does (client-boot-render, the layout's columnMode): while the two would have less than 690
// together, what is open at the side has the whole column. Its header has an arrow back in
// place of the x, which goes to what the pane showed before or to the conversation, and a
// navigation shows what it went to. The sidebar stays, and so does the one of Files and the
// list of Activity and of the DMs: they are Slack's sidebar there.
//
// A window of its own (own_window.go) has a limit of its own, 785 for all of it.

import (
	"gioui.org/layout"
	"gioui.org/unit"
)

// oneColumnUnder is the least room, dp, in which the two are side by side.
const oneColumnUnder = 690

// oneColumn: the pane has the place of the conversation, in room px for both.
func (a *App) oneColumn(gtx layout.Context, room int) bool {
	switch {
	case a.own != nil:
		return !a.own.thread && room < gtx.Dp(ownColumnsFrom-2*ownInset)
	case a.savedListClamped(): // the list is the view the pane is beside
		return false
	}
	return room < gtx.Dp(oneColumnUnder)
}

// listColumn is how much of a panel w px wide the page's own list has, beside which are the
// conversation and the pane. It takes the drags of the list's edge.
func (a *App) listColumn(gtx layout.Context, w int) int {
	c := a.Core()
	if c == nil || a.own != nil {
		return 0
	}
	switch a.router.Current().Page() {
	case "files":
		return a.HomeSidebarWidth(gtx)
	case "dms":
		return a.WideSidebarWidth(gtx, w, false)
	case "activity":
		if !c.ActivityRemovePersistentDetailPanel() {
			return a.WideSidebarWidth(gtx, w, c.ActivityInbox())
		}
	}
	return 0
}

// HomeSidebarWidth is views.HomeSidebar.
func (a *App) HomeSidebarWidth(gtx layout.Context) int {
	return gtx.Dp(unit.Dp(a.sidebar.width))
}

// SecondaryAlone is popups.SecondarySolo: what is being laid out is the pane, and it has the
// window's only column.
func (a *App) SecondaryAlone() bool {
	return a.pane != paneSplit && a.navSrc == srcSecondary && a.secondary.alone
}

// keyboardToTheColumn has who was writing in the conversation write in the thread as it takes
// the conversation's place.
func (a *App) keyboardToTheColumn() {
	s := &a.secondary
	was := s.beside
	if s.beside = !s.alone; !was || !s.alone || s.kind != secThread {
		return
	}
	r := a.router.Current()
	if c := a.convos[r.Channel()+"/"]; c != nil {
		if f, ok := c.comp.(interface{ Focused() bool }); ok && f.Focused() {
			a.FocusThreadComposer(s.channel, s.ts)
		}
	}
}

// ListChose is for a page whose own list has what was picked show beside it, with no
// navigation (the DMs, Activity): the pane that has the conversation's place closes.
func (a *App) ListChose() {
	if a.secondary.alone {
		a.secondary = secondaryState{width: a.secondary.width}
	}
}

// showWhatItWentTo closes the pane that has the conversation's place as the window goes to r.
func (a *App) showWhatItWentTo(r Route) {
	if a.secondary.alone && r.Thread() == "" {
		a.secondary = secondaryState{width: a.secondary.width}
	}
}
