package huddleui

import (
	"image"
	"image/color"

	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget"

	vclip "github.com/some-du6e/clack/internal/clip"
	"github.com/some-du6e/clack/internal/ui/popups"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// The recorder's mini panel (VideoRecorderMiniPanel), over the screen while it is
// recorded: a window of 574×66 like the huddle's (minipanel.go), which a capture leaves
// out. Your picture in a blue edge; the countdown, or the time and what is recorded;
// "Stop Sharing" when the camera would go on alone; "Pause" and "Stop".

const clipPanelW, clipPanelH = 574, 66

var clipLive = color.NRGBA{R: 0x1d, G: 0x9b, B: 0xd1, A: 0xff}

// clipPanelClicks are its buttons', apart from the dialog's: two windows draw them.
type clipPanelClicks struct {
	share, pause, stop widget.Clickable
}

func (w *clipWindow) drawPanel(gtx C, th *theme.Theme, sz image.Point) {
	dp := gtx.Dp
	k := &w.onPanel
	st := w.rec.State()
	if k.share.Clicked(gtx) {
		w.rec.Pick(nil)
	}
	if k.pause.Clicked(gtx) {
		w.toggle()
	}
	if k.stop.Clicked(gtx) {
		w.rec.Stop()
	}
	cl := popups.ColorsOf(th)
	theme.Fill(gtx, image.Rectangle{Max: sz}, cl.ModalBg)
	drag := clip.Rect{Max: sz}.Push(gtx.Ops) // the buttons over it aren't part of it
	system.ActionInputOp(system.ActionMove).Add(gtx.Ops)
	drag.Pop()

	face := dp(24 + 2*(3+2))
	x := dp(12)
	at(gtx, image.Pt(x, (sz.Y-face)/2), image.Pt(face, face), func(gtx C) D {
		theme.Border(gtx, image.Rect(0, 0, face, face), dp(8), dp(2), clipLive)
		in := dp(5)
		at(gtx, image.Pt(in, in), image.Pt(face-2*in, face-2*in), func(gtx C) D {
			avatar(gtx, th, w.h.Images(), w.c.avatarURL(w.c.selfID(), face-2*in), image.Pt(face-2*in, face-2*in), dp(4))
			return D{}
		})
		return D{}
	})
	x += face + dp(12)

	top := (sz.Y - dp(36)) / 2
	right := sz.X - dp(16)
	if st == vclip.Counting {
		right -= rightButton(gtx, th, &k.stop, popups.BtnDanger, nsClips.T("Stop Recording"), right, top) + dp(12)
		txt := ellipsize(gtx, th, 18, theme.Black, nsClips.T("Recording begins in {seconds}…", "seconds", max(1, w.rec.Left())), right-x)
		ls := labelSize(gtx, th, 18, theme.Black, txt)
		at(gtx, image.Pt(x, (sz.Y-ls.Y)/2), ls, func(gtx C) D { return th.Label(gtx, 18, theme.Black, cl.Fg, txt) })
		return
	}
	right -= rightButton(gtx, th, &k.stop, popups.BtnDanger, nsClips.T("Stop"), right, top) + dp(8)
	icon, label := "pause", nsClips.T("Pause")
	if st == vclip.Paused {
		icon, label = "play", nsClips.T("Resume")
	}
	m := op.Record(gtx.Ops)
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(sz.X, dp(36))}
	d := quietButton(g, th, &k.pause, icon, label)
	call := m.Stop()
	right -= d.Size.X
	at(gtx, image.Pt(right, top), d.Size, func(gtx C) D { call.Add(gtx.Ops); return d })
	right -= dp(8)
	if w.rec.CameraOn() {
		theme.Fill(gtx, image.Rect(right, top, right+max(1, dp(1)), top+dp(36)), cl.Ring)
		right -= dp(12)
		right -= rightButton(gtx, th, &k.share, popups.BtnOutline, nsClips.T("Stop Sharing"), right, top) + dp(12)
	}
	clock := clipClock(w.rec.Elapsed()) + " / " + clipClock(vclip.VideoTimeLimit)
	what := ""
	if src, ok := w.rec.Picked(); ok {
		what = nsClips.T("Recording {screenName}", "screenName", sourceName(src))
	}
	ls := labelSize(gtx, th, 15, theme.Bold, clock)
	what = ellipsize(gtx, th, 13, theme.Regular, what, right-x)
	hs := labelSize(gtx, th, 13, theme.Regular, what)
	y := (sz.Y - ls.Y - hs.Y) / 2
	at(gtx, image.Pt(x, y), ls, func(gtx C) D { return th.Label(gtx, 15, theme.Bold, cl.Fg, clock) })
	at(gtx, image.Pt(x, y+ls.Y), hs, func(gtx C) D { return th.Label(gtx, 13, theme.Regular, cl.Fg2, what) })
}
