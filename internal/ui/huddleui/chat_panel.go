package huddleui

import (
	"image"

	"gioui.org/app"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/ui/composer"
	"github.com/some-du6e/clack/internal/ui/messages"
	"github.com/some-du6e/clack/internal/ui/openurl"
	"github.com/some-du6e/clack/internal/ui/popups"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// The side panel with what is written beside the huddle, as in Slack's huddle
// window (client-huddle-thread-view): the huddle's thread, or the conversation
// it is in when it has none. It draws the same list and composer as the main
// window; both windows hold slackc's frame lock while they draw, so the two
// never touch what those share at the same time.

const (
	chatPanelW  = 380
	chatHeaderH = 44
)

type chatPanel struct {
	open    bool
	ch, ts  string
	list    chatList
	comp    *composer.Composer
	app     *core.App
	compH   int
	window  image.Point // its size
	widened bool
}

type chatList interface {
	Layout(gtx layout.Context) layout.Dimensions
	JumpToOwnSend(cid string, files bool)
	EditLast() bool
	Edit(ts string)
}

// toggleChat opens the panel, ready to write, or closes it.
func (w *window) toggleChat() {
	p := &w.chat
	if p.open = !p.open; !p.open {
		p.drop()
	}
	w.invalidate()
}

// drop lets the conversation go, its draft kept. Under the frame lock.
func (p *chatPanel) drop() {
	if p.comp != nil {
		p.comp.Close()
		messages.CloseBeside(p.app)
	}
	p.list, p.comp, p.ch, p.ts, p.compH = nil, nil, "", "", 0
}

// chatPanelWidth is the panel's width this frame (0: none).
func (w *window) chatPanelWidth(gtx C) int {
	if !w.chat.open || w.popout != "" || w.c.h.Core() == nil {
		return 0
	}
	pw, full := gtx.Dp(chatPanelW), gtx.Constraints.Max
	if full.X-pw >= gtx.Dp(ccCallMinW) {
		return pw
	}
	if w.w != nil && !w.chat.widened { // room for it, once
		w.chat.widened = true
		px := max(gtx.Metric.PxPerDp, .1)
		win, size := w.w, app.Size(unit.Dp(float32(full.X)/px+chatPanelW), unit.Dp(max(float32(full.Y)/px, 520)))
		go win.Option(size) // never from a frame (close)
	}
	return max(0, full.X-gtx.Dp(ccCallMinW))
}

func (w *window) layoutChat(gtx C, st huddle.State, r image.Rectangle) {
	p, h := &w.chat, chatHost{winHost{w}}
	ch, ts := st.Channel, ""
	if st.ThreadTS != "" {
		ch, ts = firstNonEmpty(st.ThreadChannel, st.Channel), st.ThreadTS
	}
	if ch == "" || r.Dx() < gtx.Dp(200) {
		return
	}
	if p.ch != ch || p.ts != ts || p.list == nil {
		p.drop()
		p.ch, p.ts, p.app = ch, ts, h.Core()
		if ts == "" {
			p.list = messages.NewChannelViewIn(h, ch, "huddle")
		} else {
			p.list = messages.NewThreadViewIn(h, ch, ts, "huddle")
		}
		list := p.list
		p.comp = composer.New(h, ch, ts)
		p.comp.OnSend = func(cid string, files bool) { list.JumpToOwnSend(cid, files) }
		p.comp.OnEditLast = func() { list.EditLast() }
		p.comp.Focus()
	}
	th := w.panelTheme()
	th.Images, th.EmojiStyle = w.th.Images, w.th.EmojiStyle
	defer op.Offset(r.Min).Push(gtx.Ops).Pop()
	sz := r.Size()
	defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
	theme.Fill(gtx, image.Rectangle{Max: sz}, th.C.Bg)
	theme.Fill(gtx, image.Rect(0, 0, gtx.Dp(1), sz.Y), th.C.Border)

	headH := 0 // a thread's list has its own
	if ts == "" {
		headH = w.chatHeader(gtx, th, sz)
	}

	// the composer first: the list gets the height it leaves
	cg := gtx
	cg.Constraints = layout.Constraints{Max: image.Pt(sz.X, max(0, sz.Y-headH))}
	// their popups go by where they are in the window
	p.comp.Origin = r.Min.Add(image.Pt(0, sz.Y-p.compH))
	switch l := p.list.(type) {
	case *messages.ChannelView:
		l.Origin = r.Min.Add(image.Pt(0, headH))
	case *messages.ThreadView:
		l.Origin = r.Min.Add(image.Pt(0, headH))
	}
	m := op.Record(gtx.Ops)
	cd := p.comp.Layout(cg)
	draw := m.Stop()
	if p.compH != cd.Size.Y {
		p.compH = cd.Size.Y
		w.invalidate() // its popups go by where it was
	}
	if lh := sz.Y - headH - p.compH; lh > 0 {
		at(gtx, image.Pt(0, headH), image.Pt(sz.X, lh), func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(sz.X, lh))
			defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
			return p.list.Layout(gtx)
		})
	}
	defer op.Offset(image.Pt(0, sz.Y-p.compH)).Push(gtx.Ops).Pop()
	draw.Add(gtx.Ops)
}

// chatHeader draws the top of a conversation's panel and returns its height.
func (w *window) chatHeader(gtx C, th *theme.Theme, sz image.Point) int {
	headH := gtx.Dp(chatHeaderH)
	title := nsHuddles.T("Messages")
	ls := labelSize(gtx, th, 15, theme.Bold, title)
	at(gtx, image.Pt(gtx.Dp(16), (headH-ls.Y)/2), ls, func(gtx C) D { return th.Label(gtx, 15, theme.Bold, th.C.Fg, title) })
	btn := gtx.Dp(28)
	x := w.click("chat-close")
	at(gtx, image.Pt(sz.X-gtx.Dp(10)-btn, (headH-btn)/2), image.Pt(btn, btn), func(gtx C) D {
		gtx.Constraints = layout.Exact(image.Pt(btn, btn))
		return x.Layout(gtx, func(gtx C) D {
			if x.Hovered() {
				theme.RRect(gtx, image.Rectangle{Max: image.Pt(btn, btn)}, gtx.Dp(6), th.C.BgHover)
			}
			iconAt(gtx, image.Pt(btn, btn), "close", 18, th.C.FgMuted)
			return D{Size: image.Pt(btn, btn)}
		})
	})
	theme.Fill(gtx, image.Rect(0, headH-gtx.Dp(1), sz.X, headH), th.C.Border)
	return headH
}

// chatHost is the panel's window for its list and composer. What needs the
// room of the main window opens there.
type chatHost struct{ winHost }

// WindowSize is this window's, for what the composer keeps inside it.
func (h chatHost) WindowSize() image.Point { return h.w.chat.window }

// BesideMain is messages.BesideHost.
func (h chatHost) BesideMain() {}

func (h chatHost) Theme() *theme.Theme { return h.w.panelTheme() }

func (h chatHost) OpenEmojiPicker(anchor image.Point, onPick func(string)) {
	h.ShowOverlay(popups.NewEmojiPickerAt(h, anchor, onPick))
}

func (h chatHost) OpenMessageMenu(anchor image.Point, m core.Message) {
	h.ShowOverlay(popups.NewMessageMenuOpts(h, anchor, m, popups.MessageMenuOpts{
		OnEdit: func() {
			if l := h.w.chat.list; l != nil {
				l.Edit(m.TS)
			}
		},
		OnReply: func() { h.OpenThread(m.Channel, firstNonEmpty(m.ThreadTS, m.TS)) }}))
}

func (h chatHost) OpenThread(channel, ts string) {
	h.winHost.OpenThread(channel, ts)
	h.raise()
}

func (h chatHost) Navigate(route string) {
	h.winHost.Navigate(route)
	h.raise()
}

// CloseSecondary is the thread's own close button.
func (h chatHost) CloseSecondary() {
	if h.w.chat.open {
		h.post(h.w.toggleChat)
	}
}

func (h chatHost) OpenLightbox(img richtext.Image, m core.Message) {
	if l, ok := h.w.c.h.(interface {
		OpenLightbox(richtext.Image, core.Message)
	}); ok {
		h.w.c.post(func() { l.OpenLightbox(img, m); h.w.c.h.Invalidate() })
		h.raise()
	}
}

func (h chatHost) OpenProfile(_ image.Point, userID string) {
	if m, ok := h.w.c.h.(interface{ OpenProfile(image.Point, string) }); ok {
		h.w.c.post(func() { m.OpenProfile(image.Point{}, userID); h.w.c.h.Invalidate() })
		h.raise()
	}
}

// FollowLink is messages.LinkFollower: a link to a message or a conversation
// opens in the main window, any other in the browser.
func (h chatHost) FollowLink(url string, openRoot bool) bool {
	m, ok := h.w.c.h.(messages.LinkFollower)
	if !ok {
		return false
	}
	h.w.c.post(func() {
		if !m.FollowLink(url, openRoot) {
			_ = openurl.Open(url)
			return
		}
		h.w.c.h.Invalidate()
		if r, ok := m.(interface{ RaiseMainWindow() }); ok {
			r.RaiseMainWindow()
		}
	})
	return true
}

func (h chatHost) raise() {
	if m, ok := h.w.c.h.(interface{ RaiseMainWindow() }); ok {
		h.w.c.post(m.RaiseMainWindow)
	}
}
