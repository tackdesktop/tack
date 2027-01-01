package ui

import (
	"github.com/some-du6e/clack/internal/huddle"
	"image"
	"slices"
	"strings"

	"gioui.org/layout"

	"github.com/some-du6e/clack/internal/ui/huddleui"
	"github.com/some-du6e/clack/internal/ui/popups"
)

// The huddle windows run the inspect tool (inspect_wire.go's InspectOn
// and the rest).
var _ huddleui.InspectHost = (*App)(nil)

// SetHuddleLine has huddles whose room asks for it carried by f's lines
// (huddle/line.go). Call it before the window opens.
func (a *App) SetHuddleLine(f func(channel string) huddle.Line) { a.hudLine = f }

// SetHuddleListen has the captions of those huddles made by f, on this
// computer. Call it before the window opens.
func (a *App) SetHuddleListen(f func(channel string, hear func(huddle.Heard) string) (huddle.Listener, error)) {
	a.hudListen = f
}

// CallHere starts channel's huddle, of the workspace that isn't Slack's;
// otherwise runs when another workspace is the one showing. Any goroutine.
func (a *App) CallHere(channel string, otherwise func()) {
	a.Post(func() {
		if c := a.Core(); c == nil || !c.NotSlack {
			go otherwise()
			return
		}
		a.huddles().Start(channel)
	})
}

// huddles is the native huddle controller (internal/ui/huddleui): the
// sidebar huddle bar, the header's huddle button and the huddle window.
func (a *App) huddles() *huddleui.Controller {
	if a.hud == nil {
		huddleui.AppName = AppName
		a.hud = huddleui.New(a)
		if f := a.hudLine; f != nil {
			a.hud.Tweak = func(o *huddle.Options) { o.Line, o.Listen = f, a.hudListen }
		}
		if s := a.opts.Service; s != nil {
			a.hud.Assistant = s.ClaudeConv
		}
		a.hudLive.Store(a.hud)
	}
	return a.hud
}

// sbHuddleSync asks core for new sections when the conversations with a
// huddle on change (huddleui HuddleChannels, which core's sidebar rules
// read through SetHuddleChannels): Slack's lJBI keeps a closed DM with
// one and keeps a row its section's filter would hide (huddleChannelIds).
// The controller's Gen says cheaply whether anything moved. UI goroutine,
// each sidebar frame.
func (a *App) sbHuddleSync() {
	if a.data == nil || a.hud == nil {
		return
	}
	s := &a.sidebar
	g := a.hud.Gen()
	if g == s.hudGen {
		return
	}
	s.hudGen = g
	ids := make([]string, 0, 4)
	for id := range a.hud.HuddleChannels() {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	if k := strings.Join(ids, ","); k != s.hudKey {
		s.hudKey = k
		a.data.resnapshot(a)
	}
}

// imagesReady is the image cache's repaint callback (any goroutine): the
// main window, and the huddle windows, which draw from the same cache.
func (a *App) imagesReady() {
	a.Invalidate()
	if h := a.hudLive.Load(); h != nil {
		h.ImagesChanged()
	}
}

// layoutHuddleDock draws Slack's docked huddle bar (HuddleBottomBar) in
// the window's bottom row while you're in a huddle: under the rail and
// the workspace, which layoutShell and layoutBBM end above it.
func (a *App) layoutHuddleDock(gtx layout.Context) {
	hud := a.huddles()
	h := hud.DockHeight(gtx)
	if h == 0 {
		return
	}
	sz := gtx.Constraints.Max
	r := image.Rect(0, sz.Y-h, sz.X, sz.Y)
	hud.SetDockOrigin(r.Min)
	a.th.Chrome = true // the client's chrome scope, like the sidebar
	atExact(gtx, r.Min, r.Size(), func(gtx layout.Context) layout.Dimensions { return hud.LayoutDock(gtx, a.th) })
	a.th.Chrome = false
}

// StartHuddle starts or joins the huddle in a channel or DM (views'
// Huddles page calls it through its Host).
func (a *App) StartHuddle(ch string) { a.huddles().Start(ch) }

// HuddleJoinFailed is Slack's HuddleErrorModal for a start or join that
// can't happen (views' Huddles page).
func (a *App) HuddleJoinFailed() { a.huddles().JoinFailed(nil) }

// JoinHuddleFrom starts or joins the huddle in ch from one of Slack's
// entry points (a huddle message's Join Huddle: huddle_message_button).
func (a *App) JoinHuddleFrom(ch, entry string) { a.huddles().Begin(ch, entry) }

// SlashHuddle is the composer's /huddle: start or join the huddle in ch
// (through Slack's startHuddle thunk, like the header button).
func (a *App) SlashHuddle(ch string) { a.huddles().Begin(ch, "") }

// huddleConvs are the conversations one can huddle in, the latest first:
// not the one with yourself, nor an app's.
func (a *App) huddleConvs() []popups.SectionConv {
	m := a.model()
	out := slices.DeleteFunc(a.sidebarConvs(), func(s popups.SectionConv) bool {
		c := m.conv(s.ID)
		return c == nil || c.Self || c.Bot || c.BotDM || c.Kind == "app" || c.Doc != ""
	})
	for i := range out {
		switch c := m.conv(out[i].ID); c.Kind {
		case "im":
			out[i].Avatar = c.Avatar
		case "mpim":
			out[i].Members = c.Members
		}
	}
	slices.SortStableFunc(out, func(x, y popups.SectionConv) int {
		return strings.Compare(m.conv(y.ID).Latest, m.conv(x.ID).Latest)
	})
	return out
}

// OpenHuddleStart opens Slack's HuddleInviteStartModal ("Start a Huddle":
// pick who to huddle with); entry is startHuddle's entry point (the
// Create menu, the Huddles page's New huddle).
func (a *App) OpenHuddleStart(entry string) {
	if a.Core() == nil {
		a.Toast("Sign in to start a huddle")
		return
	}
	a.showOnce(singleHuddleStart, func() Overlay {
		return popups.NewHuddleStartModal(a, a.huddleConvs(), func(ch string) { a.huddles().Begin(ch, entry) })
	})
}

// OpenHuddleStartWith is HuddleInviteStartModal with one of the Huddles
// page's suggestions picked (Slack's channelSuggestion /
// memberSuggestionId): the conversation, or the person's DM.
func (a *App) OpenHuddleStartWith(entry, channel, member string) {
	if a.Core() == nil {
		a.Toast("Sign in to start a huddle")
		return
	}
	cands := a.huddleConvs()
	pick := channel
	if member != "" {
		for _, c := range a.Core().RecentSnapshot().Convs { // UI goroutine: never waits for boot
			if c.Kind == "im" && c.User == member {
				pick = c.ID
				break
			}
		}
		if pick != "" && !slices.ContainsFunc(cands, func(c popups.SectionConv) bool { return c.ID == pick }) {
			name := member
			if u, ok := a.Core().User(member); ok {
				name = u.Name
			}
			cands = append([]popups.SectionConv{{ID: pick, Name: name, Icon: "dms", DM: true}}, cands...)
		}
	}
	m := popups.NewHuddleStartModal(a, cands, func(ch string) { a.huddles().Begin(ch, entry) })
	if pick != "" {
		m.Pick(pick)
	}
	a.ShowOverlay(m)
}

// ActiveHuddleChannel is activeHuddleChannelId: the conversation of the
// huddle you're in ("" when none), for the Huddles page.
func (a *App) ActiveHuddleChannel() string {
	if s := a.huddles().Session(); s != nil {
		return s.Channel()
	}
	return ""
}

// LeaveHuddle is the Huddles page's Leave (stopHuddle).
func (a *App) LeaveHuddle() { a.huddles().Leave() }

// SupportsHuddles is doesChannelSupportHuddles for the Huddles page's
// channel suggestions.
func (a *App) SupportsHuddles(ch string) bool { return a.huddles().SupportsHuddles(ch) }

// toggleHuddle is Cmd/Ctrl+Shift+H: leave the huddle you're in, else start
// or join the one in the conversation on screen.
func (a *App) toggleHuddle() { a.huddles().ShortcutToggle(a.router.Current().Channel()) }

// CopyText puts text on the clipboard at the next frame (huddleui's copy
// huddle link answers off the UI goroutine).
func (a *App) CopyText(s string) {
	a.Post(func() { a.copyText(s) })
}

// ScheduleHuddle opens Slack's Schedule Huddle modal for a channel or DM.
func (a *App) ScheduleHuddle(ch string) {
	if a.SchedulesHuddles() {
		a.scheduleHuddle(ch)
		return
	}
	a.ShowOverlay(popups.NewHuddleScheduleModal(a, ch))
}

// HuddleMemberMenu is the profile card's Huddle call menu for a person
// (popups.huddleHost).
func (a *App) HuddleMemberMenu(user string) []popups.MenuItem {
	return a.huddles().MemberMenuItems(user)
}

// HuddleCallMenu is CallMenu's huddle rows for a channel (channel
// details' Start a Call ▾, views/details_call.go).
func (a *App) HuddleCallMenu(ch string) []popups.MenuItem {
	return a.huddles().CallMenuItems(ch)
}

// openHuddleMenu opens the header caret's menu under caret (window
// coordinates), where Slack's MenuTrigger puts it (huddleui.MenuAnchor).
func (a *App) openHuddleMenu(gtx layout.Context, ch string, caret image.Rectangle) {
	items := a.huddles().MenuItems(ch)
	w := huddleui.MenuWidth(gtx, a.th, items)
	a.ShowOverlay(popups.NewMenuOpts(a, items, popups.MenuOpts{Width: w, Anchor: huddleui.MenuAnchor(gtx, caret, w), Side: popups.Below}))
}

// HuddleLayouts is huddleui's: where the huddle window was left. Any goroutine.
func (a *App) HuddleLayouts() (l huddleui.WindowLayouts) {
	if p := a.hudWin.Load(); p != nil {
		l = *p
	}
	return l
}

// SetHuddleLayouts keeps it. Any goroutine.
func (a *App) SetHuddleLayouts(l huddleui.WindowLayouts) {
	if a.HuddleLayouts() == l {
		return
	}
	a.hudWin.Store(&l)
	a.Post(func() {
		a.prefs.HuddleWindow = &l
		a.savePrefsSoon()
	})
}
