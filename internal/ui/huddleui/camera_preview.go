package huddleui

import (
	"image"
	"image/color"
	"log"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"

	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/icons"
	"github.com/some-du6e/clack/internal/ui/popups"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// Video preview (HuddleCameraPreviewMenu, boot-render build 1798548199), in the
// camera's menu: a card over its caret, .p-huddle_camera_preview_menu__wrapper 240px
// wide with 12px at the sides, 8px between its parts, holding
//
//   - a square of at most 216px, --sk_foreground_low_solid under a spinner until the
//     picture comes;
//   - "Camera source" (15px bold) over a select of the cameras;
//   - at the right, "Dismiss" and "Turn On", or "Switch Camera" when yours is on.
//
// Nobody sees it. Another camera picked there is only tried: the huddle's stays until
// the button. Slack warns that the video background isn't in the preview; here it is,
// so the warning isn't.

const (
	cpW    = 240
	cpSide = 12
	cpGap  = 8
)

type cameraPreview struct {
	c      *Controller
	s      *huddle.Session
	h      popups.Host
	anchor image.Rectangle

	cams   []huddle.VideoDevice
	at     int // the camera looked at
	p      *huddle.Preview
	opened string // p's
	vids   videoOps

	source, dismiss, turn widget.Clickable
	scrim                 int
	focus, done           bool
	card                  image.Rectangle
}

func (c *Controller) previewCamera(s *huddle.Session, ph popups.Host, anchor image.Rectangle) {
	p := &cameraPreview{c: c, s: s, h: ph, anchor: anchor, cams: listCameras()}
	p.at = huddle.CameraInUse(p.cams)
	ph.ShowOverlay(p)
}

func (p *cameraPreview) Dismissed() bool       { return p.done }
func (p *cameraPreview) Rect() image.Rectangle { return p.card }
func (p *cameraPreview) FocusHome() event.Tag  { return &p.scrim }

func (p *cameraPreview) Dismiss() {
	p.done = true
	p.look("", false)
}

// look opens the camera called id, or none.
func (p *cameraPreview) look(id string, on bool) {
	if on == (p.p != nil) && p.opened == id {
		return
	}
	if old := p.p; old != nil {
		p.p = nil
		go old.Close() // the system takes a moment over it
	}
	p.opened = id
	if on {
		o := huddle.Options{Logf: log.Printf, OnChange: p.h.Invalidate, VideoEffect: p.c.videoEffect()}
		if p.c.Tweak != nil {
			p.c.Tweak(&o)
		}
		p.p = huddle.StartCameraPreview(o, id)
		p.c.looking.Store(p.p)
	}
}

// stopLooking closes the camera being previewed: the huddle is over, and the window the
// preview is in may not be drawn again.
func (c *Controller) stopLooking() {
	if p := c.looking.Swap(nil); p != nil {
		go p.Close()
	}
}

// dropOverlays ends what was open over a window that is gone, a camera's preview with it.
func (w *window) dropOverlays() {
	w.mu.Lock()
	ovs := w.overlays
	w.overlays = nil
	w.mu.Unlock()
	for _, o := range ovs {
		if p, ok := o.(*cameraPreview); ok {
			p.Dismiss()
		}
	}
}

// picture is what the camera looked at shows: the huddle's own where it is the one
// in use, as not every system opens a camera twice.
func (p *cameraPreview) picture(st huddle.State) (img paint.ImageOp, ok bool, state huddle.CameraState) {
	if p.at < 0 {
		p.look("", false)
		return img, false, huddle.CameraOff
	}
	if st.Camera.State == huddle.CameraOn && p.at == huddle.CameraInUse(p.cams) {
		p.look("", false)
		img, ok = p.vids.get(p.s, huddle.SelfVideoKey)
		return img, ok, huddle.CameraOn
	}
	p.look(p.cams[p.at].ID, true)
	if e := p.c.videoEffect(); p.p.VideoEffect() != e {
		p.p.SetVideoEffect(e)
	}
	if f := p.p.Frame(); f.Img != nil {
		return p.vids.frame("preview "+p.opened, f.Img, f.Seq), true, huddle.CameraOn
	}
	return img, false, p.p.Camera().State
}

// use turns the huddle's camera on, or switches it, to the one looked at.
func (p *cameraPreview) use(on bool) {
	if p.at < 0 {
		return
	}
	s, looked := p.s, p.p
	same := on && p.at == huddle.CameraInUse(p.cams)
	p.p, p.opened, p.done = nil, "", true
	if !same {
		huddle.SelectCamera(p.cams[p.at].ID)
	}
	go func() {
		if looked != nil {
			looked.Close()
		}
		switch {
		case !on:
			s.SetCamera(true)
		case !same:
			s.SwitchCamera()
		}
	}()
}

func (p *cameraPreview) Layout(gtx C) D {
	win := gtx.Constraints.Max
	st := p.s.State()
	on := st.Camera.State == huddle.CameraOn || st.Camera.State == huddle.CameraStarting
	if p.dismiss.Clicked(gtx) || p.s != p.c.Session() {
		p.Dismiss()
	}
	if p.turn.Clicked(gtx) {
		p.use(on)
	}
	for !p.done {
		e, ok := gtx.Event(pointer.Filter{Target: &p.scrim, Kinds: pointer.Press}, key.FocusFilter{Target: &p.scrim},
			key.Filter{Focus: &p.scrim, Name: key.NameEscape},
			key.Filter{Focus: &p.scrim, Name: key.NameReturn})
		if !ok {
			break
		}
		switch e := e.(type) {
		case pointer.Event:
			if !image.Pt(int(e.Position.X), int(e.Position.Y)).In(p.card) {
				p.Dismiss()
			}
		case key.Event:
			if e.State != key.Press {
				break
			}
			if e.Name == key.NameReturn { // autoFocus: the primary button
				p.use(on)
			} else {
				p.Dismiss()
			}
		}
	}
	if p.done {
		return D{Size: win}
	}
	func() {
		defer clip.Rect{Max: win}.Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, &p.scrim)
	}()
	if !p.focus {
		p.focus = true
		gtx.Execute(key.FocusCmd{Tag: &p.scrim})
	}

	th := p.h.Theme()
	cl := popups.ColorsOf(th)
	dp := gtx.Dp
	side, gap := dp(cpSide), dp(cpGap)
	width := min(dp(cpW), win.X-2*dp(8))
	inner := width - 2*side
	titleH, selH, btnH := dp(22), dp(36), dp(36)
	rest := side + gap + titleH + gap + selH + gap + side + btnH + side
	// in a small window the picture gives way
	pic := max(dp(96), min(inner, dp(216), p.anchor.Min.Y-dp(8+8)-rest))
	sz := image.Pt(width, pic+rest)
	x := max(dp(8), min((p.anchor.Min.X+p.anchor.Max.X-width)/2, win.X-width-dp(8)))
	y := max(dp(8), min(p.anchor.Min.Y-dp(8)-sz.Y, win.Y-sz.Y-dp(8)))
	p.card = image.Rectangle{Min: image.Pt(x, y), Max: image.Pt(x+width, y+sz.Y)}

	at(gtx, p.card.Min, sz, func(gtx C) D {
		box := image.Rectangle{Max: sz}
		theme.RRect(gtx, box.Inset(-max(1, dp(1))), dp(9), cl.Ring)
		theme.RRect(gtx, box, dp(8), cl.Bg)
		at(gtx, image.Pt((width-pic)/2, side), image.Pt(pic, pic), func(gtx C) D { p.video(gtx, th, cl, st, pic); return D{} })
		y := side + pic + gap
		at(gtx, image.Pt(side, y), image.Pt(inner, titleH), func(gtx C) D {
			return th.Label(gtx, 15, theme.Bold, cl.Fg, i18n.L("Camera source"))
		})
		y += titleH + gap
		at(gtx, image.Pt(side, y), image.Pt(inner, selH), func(gtx C) D { return p.sourceBox(gtx, th, cl, image.Pt(inner, selH)) })
		y += selH + gap + side
		label := i18n.L("Turn On")
		if on {
			label = i18n.L("Switch Camera")
		}
		right := width - side
		right -= rightButton(gtx, th, &p.turn, popups.BtnPrimary, label, right, y) + gap
		rightButton(gtx, th, &p.dismiss, popups.BtnOutline, i18n.L("Dismiss"), right, y)
		return D{Size: sz}
	})
	return D{Size: win}
}

// rightButton draws a button that ends at x, and returns its width.
func rightButton(gtx C, th *theme.Theme, c *widget.Clickable, kind popups.BtnKind, label string, x, y int) int {
	m := op.Record(gtx.Ops)
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(x, 1<<16)}
	d := popups.Button(g, th, c, kind, popups.BtnMedium, label, "", 0)
	call := m.Stop()
	at(gtx, image.Pt(x-d.Size.X, y), d.Size, func(gtx C) D { call.Add(gtx.Ops); return d })
	return d.Size.X
}

func (p *cameraPreview) video(gtx C, th *theme.Theme, cl *popups.Colors, st huddle.State, d int) {
	sz := image.Pt(d, d)
	img, ok, state := p.picture(st)
	if ok {
		cover(gtx, img, sz, gtx.Dp(4))
		return
	}
	theme.RRect(gtx, image.Rectangle{Max: sz}, gtx.Dp(4), cl.Tab)
	why := ""
	switch {
	case p.at < 0:
		why = nsHuddles.T("No cameras found")
	case state == huddle.CameraDenied:
		why = i18n.L("Open your system settings to allow camera access")
	case state == huddle.CameraFailed || state == huddle.CameraUnsupported || state == huddle.CameraOff:
		why = i18n.L("Couldn't start your camera")
	}
	if why == "" {
		s := gtx.Dp(32)
		at(gtx, image.Pt((d-s)/2, (d-s)/2), image.Pt(s, s), func(gtx C) D { spinner(gtx, s, cl.Link); return D{} })
		return
	}
	centred(gtx, th, cl.Fg2, why, sz)
}

// centred is 13px text in the middle of sz, over as many lines as it takes.
func centred(gtx C, th *theme.Theme, col color.NRGBA, text string, sz image.Point) {
	lines := wrapSpans(gtx, th, 13, []span{{Text: text}}, sz.X-2*gtx.Dp(12))
	lh := gtx.Dp(18)
	y := (sz.Y - len(lines)*lh) / 2
	for _, ln := range lines {
		w := 0
		for _, s := range ln {
			w += spanWidth(gtx, th, 13, s)
		}
		drawSpanLine(gtx, th, 13, defaultEntInk(col, color.NRGBA{}), ln, (sz.X-w)/2, y, lh)
		y += lh
	}
}

// sourceBox is the select's box: its list opens over the window.
func (p *cameraPreview) sourceBox(gtx C, th *theme.Theme, cl *popups.Colors, sz image.Point) D {
	if p.source.Clicked(gtx) && len(p.cams) > 0 {
		var names []string
		for _, d := range p.cams {
			names = append(names, d.Name)
		}
		box := image.Rectangle{Max: sz}.Add(image.Pt(p.card.Min.X+gtx.Dp(cpSide), p.card.Max.Y-gtx.Dp(cpSide+36+cpSide+cpGap)-sz.Y))
		p.h.ShowOverlay(popups.NewSelectList(p.h, box, names, p.at, popups.SelectListOpts{}, func(i int) {
			if i >= 0 && i < len(p.cams) {
				p.at = i
			}
			p.focus = false // the keyboard back here
			p.h.Invalidate()
		}))
	}
	label := nsHuddles.T("No cameras found")
	if p.at >= 0 {
		label = p.cams[p.at].Name
	}
	return button(gtx, &p.source, sz, func(gtx C, hov bool) {
		box := image.Rectangle{Max: sz}
		theme.RRect(gtx, box, gtx.Dp(4), cl.Bg)
		line := cl.InputBorder
		if hov {
			line = cl.Fg3
		}
		theme.Border(gtx, box, gtx.Dp(4), max(1, gtx.Dp(1)), line)
	}, func(gtx C) D {
		is, pad := gtx.Dp(16), gtx.Dp(12)
		txt := ellipsize(gtx, th, 15, theme.Regular, label, sz.X-2*pad-is-gtx.Dp(4))
		ls := labelSize(gtx, th, 15, theme.Regular, txt)
		at(gtx, image.Pt(pad, (sz.Y-ls.Y)/2), ls, func(gtx C) D { return th.Label(gtx, 15, theme.Regular, cl.Fg, txt) })
		at(gtx, image.Pt(sz.X-pad-is, (sz.Y-is)/2), image.Pt(is, is), func(gtx C) D { return icons.GetSlack("chevron-down")(gtx, 16, cl.Fg2) })
		return D{Size: sz}
	})
}
