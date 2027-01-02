package popups

import (
	"strings"

	"gioui.org/widget"

	"github.com/some-du6e/clack/internal/ui/shortcut"
)

// SplitViewer is the ui root's split view: Slack's openInSplitView thunk
// (Fndw / 9ciC) puts a channel ("c/<id>") or thread ("c/<id>/t/<ts>")
// route in the window's one Split view container.
//
// SplitViewOK is false where Slack has no split view: Simplified layout
// mode (isBBModeEnabled; Slack's menus build no split rows there).
// InSplitView reports that the menu or control being built belongs to the
// split view itself (useShouldShowSplitViewButton, eXbF, leaves its
// "Open in split view" out there).
type SplitViewer interface {
	OpenSplit(route string)
	SplitViewOK() bool
	InSplitView() bool
}

// SecondaryRight, set by the ui root, is the window x where the secondary
// pane ends: the window's right inset, or the split view's column while
// one shows. Nil: the right inset.
var SecondaryRight func() int

// SplitKey is the "Open in split view" rows' key (Slack's dataQa
// channel_ctx_open_split). A row keyed SplitKey+":hidden" is one Slack
// leaves out; StripSplitView drops it.
const SplitKey = "channel_ctx_open_split"

// SplitHint is the shortcut Slack's split rows show: the modifier click
// that opens the same view in the split view (shouldSplit, module 5Nta:
// the platform's Cmd key with Alt), "⌘ Opt Click" on macOS and
// "Ctrl Alt Click" elsewhere (getTilesTemplate,
// get-activity-item-menu-template).
func SplitHint() string { return shortcut.ClickHint("Mod+Alt") }

// SplitViewItem is Slack's "Open in split view" row for route: the
// move-to-split-view icon, the modifier-click hint when hint is set, and
// openInSplitView. ok is false when h has no split view (the row then
// does nothing) or Slack wouldn't offer one (Simplified layout mode).
func SplitViewItem(h Host, route string, hint bool) (MenuItem, bool) {
	// getTilesTemplate's label and hint (the menu I18n: "Ctrl Alt Click"
	// is "Ctrl + Alt + clic" in es-ES); the key is SplitKey
	it := MenuItem{Key: SplitKey, Label: nsMenu.T("Open in split view"), Icon: "move-to-split-view"}
	if hint {
		it.Hint = nsMenu.T(SplitHint())
	}
	sv, ok := h.(SplitViewer)
	if !ok {
		return it, false
	}
	it.Do = func() { sv.OpenSplit(route) }
	it.route = route
	return it, sv.SplitViewOK()
}

// channelSplitItem is getTilesTemplate's split row in the channel menu
// (boot-render 26v2): "Open in split view" with its hint, or, with the
// channel_ia_header_refinements experiment, the "Open in…" submenu whose
// "Split view" row has no hint (for channels, private channels, group
// DMs and DMs). Slack offers it for ids that look like a channel's
// (looksLikeChannelId, jh4t) and never in Simplified layout mode.
func channelSplitItem(h Host, convID, kind string) MenuItem {
	it, _ := SplitViewItem(h, "c/"+convID, true)
	if !looksLikeChannelID(convID) {
		it.Key = SplitKey + ":hidden"
		return it
	}
	if a := h.Core(); a != nil && a.Experiment("channel_ia_header_refinements") == "on" {
		switch kind {
		case "channel", "private", "im", "mpim", "":
			sub := it
			sub.Label, sub.Hint = nsMenu.T("Split view"), ""
			return MenuItem{Key: SplitKey, Label: nsMenu.T("Open in…"), Sub: []MenuItem{sub}}
		}
	}
	return it
}

// looksLikeChannelID is Slack's looksLikeChannelId (module jh4t):
// /^(C|G|D|Z)[A-Z0-9]{8,}$/.
func looksLikeChannelID(id string) bool {
	if len(id) < 9 || !strings.ContainsRune("CGDZ", rune(id[0])) {
		return false
	}
	for _, r := range id[1:] {
		if (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// StripSplitView drops the rows of m Slack wouldn't build: hidden split
// rows, and with all every split row (no split view: Simplified layout
// mode). A separator left doubled or dangling goes too. It runs before the
// menu is first drawn (the ui root's ShowOverlay).
func StripSplitView(m *Menu, all bool) {
	if m == nil {
		return
	}
	drop := func(it MenuItem) bool {
		return it.Key == SplitKey+":hidden" || all && it.Key == SplitKey
	}
	n := 0
	for _, it := range m.items {
		if drop(it) {
			n++
		}
	}
	if n == 0 {
		return
	}
	var out []MenuItem
	for _, it := range m.items {
		if drop(it) {
			continue
		}
		if it.Separator && (len(out) == 0 || out[len(out)-1].Separator) {
			continue
		}
		out = append(out, it)
	}
	for len(out) > 0 && out[len(out)-1].Separator {
		out = out[:len(out)-1]
	}
	m.items, m.orig = out, out
	m.clicks = make([]widget.Clickable, len(out))
}

// Windower is a Host that can show a conversation in a window of its own.
type Windower interface {
	OpenInWindow(route string)
	CanOpenWindow() bool
	// InOwnWindow reports that the menu being built is in one of those, and OpenInMain
	// shows route in the main window.
	InOwnWindow() bool
	OpenInMain(route string)
}

// WindowKey is the "Open in new window" rows' key (Slack's dataQa).
const WindowKey = "channel_ctx_open_window"

// TileRows puts getTilesTemplate's other rows after m's "Open in split view": "Open in
// new window" and, in a window of a conversation's own, "Open in main view" in the place
// of both. It runs before StripSplitView.
func TileRows(m *Menu, h Windower) {
	if m == nil || !h.CanOpenWindow() {
		return
	}
	m.items = tileRows(m.items, h)
	if len(m.items) > len(m.clicks) {
		m.orig, m.clicks = m.items, make([]widget.Clickable, len(m.items))
	}
}

func tileRows(items []MenuItem, h Windower) []MenuItem {
	var out []MenuItem
	for _, it := range items {
		if it.Key != SplitKey {
			out = append(out, it)
			continue
		}
		if len(it.Sub) > 0 { // "Open in…"
			it.Sub = tileRows(it.Sub, h)
			if h.InOwnWindow() {
				it.Key = WindowKey // it isn't about a split view any more
			}
			out = append(out, it)
			continue
		}
		route := it.route
		if route == "" {
			out = append(out, it)
			continue
		}
		short := it.Label == nsMenu.T("Split view")
		label := func(long, name string) string {
			if short {
				return nsMenu.T(name)
			}
			return nsMenu.T(long)
		}
		if h.InOwnWindow() {
			out = append(out, MenuItem{Key: "open_in_sidebar_action", Label: label("Open in main view", "Main view"), Icon: "open-in-main-view", Do: func() { h.OpenInMain(route) }})
			continue
		}
		w := MenuItem{Key: WindowKey, Label: label("Open in new window", "New window"), Icon: "open-in-window", Do: func() { h.OpenInWindow(route) }}
		if it.Hint != "" {
			w.Hint = nsMenu.T(shortcut.ClickHint("Mod"))
		}
		out = append(out, it, w)
	}
	return out
}
