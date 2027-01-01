package huddleui

import (
	"image"
	"image/color"
	"log"
	"math"
	"time"

	"gioui.org/f32"
	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	vclip "github.com/some-du6e/clack/internal/clip"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/media"
	"github.com/some-du6e/clack/internal/ui/popups"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// Select Thumbnail (Slack's e1mQ and 6oIJ, client-boot-shared): which moment of a clip it
// is shown with. The dialog has the picture of that moment and, under it, the clip in
// pictures with a handle to drag along them.
//
// Slack has it behind clips_thumbnail, and tells its server the moment; what another
// service gets is the picture itself, so only there is it offered.

const (
	stripH     = 50 // .p-video_thumbnail_dialog__timeline__canvas
	stripAbove = 32 // .p-video_thumbnail_dialog__timeline's margins
	stripBelow = 4
	stillTall  = 400 // .p-video_thumbnail_dialog__video's max-height
)

// thumbPicker is the dialog, open.
type thumbPicker struct {
	w    *clipWindow
	m    *popups.Modal
	file vclip.VideoFile

	at       time.Duration // where the handle is
	got      time.Duration // the moment img is of, -1 before there is one
	img      *image.RGBA
	pic      paint.ImageOp
	loading  bool
	choosing bool
	failed   bool

	strip  []paint.ImageOp
	asked  int // how many were asked for
	width  int
	drag   gesture.Drag
	fine   bool // dragged with Shift: a tenth of the way
	fromX  float32
	fromAt time.Duration
}

// canPickThumb is whether the clip that is looked at may have another picture.
func (w *clipWindow) canPickThumb() bool {
	return w.o.Thumbs && media.Stills != nil && w.took != nil && w.took.Subtype == vclip.VideoSubtype && w.took.Duration > 0
}

func (w *clipWindow) pickThumb() *thumbPicker {
	t := &thumbPicker{w: w, file: *w.took, got: -1}
	pick := &popups.ModalButton{Label: nsClips.T("Select"), Kind: popups.BtnPrimary, Loading: func() bool { return t.choosing }}
	pick.Do = func() bool { t.choose(); return false }
	t.m = popups.NewModal(w.h, popups.ModalOpts{
		Title:   nsClips.T("Select thumbnail"),
		Body:    t.layout,
		Prepare: t.prepare,
		Buttons: []*popups.ModalButton{
			{Label: nsClips.T("Cancel"), Kind: popups.BtnOutline, Do: func() bool { return true }},
			pick,
		},
		FocusStops: func() []event.Tag { return []event.Tag{t} },
	})
	w.h.ShowOverlay(t.m)
	return t
}

// later runs f with the window's next frame.
func (w *clipWindow) later(f func()) {
	if h, ok := w.h.(winHost); ok {
		h.post(f)
		return
	}
	w.c.post(f)
}

// still is the clip's picture at a moment, nil when there is none.
func (t *thumbPicker) still(at time.Duration) *image.RGBA {
	ps, err := media.Stills(t.file.Data, t.file.Mime, []time.Duration{at}, 0, true)
	if err != nil || len(ps) == 0 {
		log.Printf("clip: no picture at %v: %v", at, err)
		return nil
	}
	return ps[0]
}

// load gets the picture under the handle, one at a time: a drag skips what it went over.
func (t *thumbPicker) load() {
	if t.loading || t.choosing || t.got == t.at {
		return
	}
	t.loading = true
	at := t.at
	go func() {
		img := t.still(at)
		t.w.later(func() {
			t.loading, t.got = false, at
			if t.img = img; img != nil {
				t.pic = paint.NewImageOp(img)
			}
			t.w.h.Invalidate()
		})
	}()
}

// choose has the clip be shown with what is under the handle.
func (t *thumbPicker) choose() {
	if t.choosing {
		return
	}
	t.choosing, t.failed = true, false
	at, img := t.at, t.img
	if t.got != at {
		img = nil
	}
	go func() {
		if img == nil {
			img = t.still(at)
		}
		t.w.later(func() {
			if img == nil || t.m.Dismissed() {
				t.choosing, t.failed = false, img == nil
				t.w.h.Invalidate()
				return
			}
			// from here on it is the clip's, in the review and where it is sent
			go func() {
				vclip.KeepPoster(t.file.Data, img)
				t.w.later(func() {
					t.choosing = false
					t.w.shownWith(img)
					t.m.Close()
					t.w.h.Invalidate()
				})
			}()
		})
	}()
}

// shownWith changes the picture of the clip that is looked at.
func (w *clipWindow) shownWith(img *image.RGBA) {
	if w.took == nil {
		return
	}
	f := *w.took
	f.First = img
	w.took, w.poster = &f, paint.NewImageOp(img)
}

// frame is how wide a picture of the strip is.
func (t *thumbPicker) frame(h int) int {
	if t.file.W <= 0 || t.file.H <= 0 {
		return h * 16 / 9
	}
	return max(1, h*t.file.W/t.file.H)
}

// fill gets the strip's pictures, as many as the width takes.
func (t *thumbPicker) fill(width, h int) {
	fw := t.frame(h)
	n := (width + fw - 1) / fw
	if n <= 0 || n == t.asked {
		return
	}
	t.asked = n
	at := make([]time.Duration, n)
	for i := range at {
		at[i] = max(100*time.Millisecond, t.file.Duration*time.Duration(i)/time.Duration(n))
	}
	go func() {
		ps, err := media.Stills(t.file.Data, t.file.Mime, at, 2*max(fw, h), false)
		if err != nil {
			log.Printf("clip: the strip: %v", err)
			return
		}
		ops := make([]paint.ImageOp, len(ps))
		for i, p := range ps {
			if p != nil {
				ops[i] = paint.NewImageOp(p)
			}
		}
		t.w.later(func() {
			if t.asked == n {
				t.strip = ops
			}
			t.w.h.Invalidate()
		})
	}()
}

func (t *thumbPicker) move(to time.Duration) {
	if !t.choosing {
		t.at = min(max(0, to), t.file.Duration)
	}
}

func (t *thumbPicker) prepare(gtx C) {
	if t.w.took == nil && !t.m.Dismissed() { // the clip is gone
		t.m.Close()
		return
	}
	long := t.file.Duration
	for {
		e, ok := t.drag.Update(gtx.Metric, gtx.Source, gesture.Horizontal)
		if !ok {
			break
		}
		if t.width <= 0 {
			continue
		}
		to := func(x float32) time.Duration {
			return time.Duration(float64(min(max(0, x/float32(t.width)), 1)) * float64(long))
		}
		switch e.Kind {
		case pointer.Press:
			gtx.Execute(key.FocusCmd{Tag: t})
			if t.fine = e.Modifiers.Contain(key.ModShift); t.fine {
				t.fromX, t.fromAt = e.Position.X, t.at
			} else {
				t.move(to(e.Position.X))
			}
		case pointer.Drag:
			if t.fine {
				t.move(t.fromAt + time.Duration(float64(e.Position.X-t.fromX)/float64(t.width)*.1*float64(long)))
			} else {
				t.move(to(e.Position.X))
			}
		}
	}
	for {
		e, ok := gtx.Event(key.FocusFilter{Target: t},
			key.Filter{Focus: t, Name: key.NameLeftArrow, Optional: key.ModShift}, key.Filter{Focus: t, Name: key.NameRightArrow, Optional: key.ModShift},
			key.Filter{Focus: t, Name: key.NameUpArrow, Optional: key.ModShift}, key.Filter{Focus: t, Name: key.NameDownArrow, Optional: key.ModShift},
			key.Filter{Focus: t, Name: key.NamePageUp, Optional: key.ModShift}, key.Filter{Focus: t, Name: key.NamePageDown, Optional: key.ModShift},
			key.Filter{Focus: t, Name: key.NameHome}, key.Filter{Focus: t, Name: key.NameEnd})
		if !ok {
			break
		}
		k, ok := e.(key.Event)
		if !ok || k.State != key.Press {
			continue
		}
		step, jump := time.Second, long/10
		if k.Modifiers.Contain(key.ModShift) {
			step, jump = step/10, jump/10
		}
		switch k.Name {
		case key.NameRightArrow, key.NameUpArrow:
			t.move(t.at + step)
		case key.NameLeftArrow, key.NameDownArrow:
			t.move(t.at - step)
		case key.NamePageUp:
			t.move(t.at + jump)
		case key.NamePageDown:
			t.move(t.at - jump)
		case key.NameHome:
			t.move(0)
		case key.NameEnd:
			t.move(long)
		}
	}
	t.load()
}

func (t *thumbPicker) layout(gtx C) D {
	th := t.w.h.Theme()
	cl := popups.ColorsOf(th)
	dp := gtx.Dp
	width := gtx.Constraints.Max.X
	t.width = width

	// the picture
	iw, ih := width, width*9/16
	if t.file.W > 0 && t.file.H > 0 {
		ih = width * t.file.H / t.file.W
	}
	if most := dp(stillTall); ih > most {
		iw, ih = iw*most/ih, most
	}
	at(gtx, image.Pt((width-iw)/2, 0), image.Pt(iw, ih), func(gtx C) D {
		sz := image.Pt(iw, ih)
		theme.RRect(gtx, image.Rectangle{Max: sz}, dp(8), clipBlack)
		if t.img != nil {
			fit(gtx, t.pic, sz, dp(8))
		}
		return D{Size: sz}
	})

	// the clip in pictures
	top, sh := ih+dp(stripAbove), dp(stripH)
	t.fill(width, sh)
	box := image.Rect(0, top, width, top+sh)
	ring := cl.Fg
	ring.A = 0x21
	if gtx.Focused(t) {
		ring = clipBlue
	}
	theme.RRect(gtx, box.Inset(-dp(2)), dp(8)+dp(2), ring)
	theme.RRect(gtx, box, dp(8), clipBlack)
	func() {
		defer clip.UniformRRect(box, dp(8)).Push(gtx.Ops).Pop()
		fw := t.frame(sh)
		for i, p := range t.strip {
			if p == (paint.ImageOp{}) {
				continue
			}
			at(gtx, image.Pt(i*fw, top), image.Pt(fw, sh), func(gtx C) D { fit(gtx, p, image.Pt(fw, sh), 0); return D{} })
		}
	}()

	// the handle
	x := 0
	if t.file.Duration > 0 {
		x = int(math.Round(float64(width) * t.at.Seconds() / t.file.Duration.Seconds()))
	}
	bar, held := lagoon(th.Dark)
	theme.Fill(gtx, image.Rect(x-dp(3), top-dp(10), x+dp(1), top+sh), bar)
	if t.drag.Dragging() {
		clock := clipClock(t.at)
		ls := labelSize(gtx, th, 13, theme.Bold, clock)
		pw, ph := max(dp(30), ls.X+2*dp(20)), ls.Y+2*dp(1)
		r := image.Rectangle{Min: image.Pt(x-dp(1)-pw/2, top-dp(8)-ph)}
		r.Max = r.Min.Add(image.Pt(pw, ph))
		theme.RRect(gtx, r, dp(6), held)
		at(gtx, r.Min.Add(image.Pt((pw-ls.X)/2, (ph-ls.Y)/2)), ls, func(gtx C) D {
			return th.Label(gtx, 13, theme.Bold, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}, clock)
		})
	} else {
		c, rad := f32.Pt(float32(x-dp(1)), float32(top-dp(15))), float32(dp(7))
		r := image.Rect(int(c.X-rad), int(c.Y-rad), int(c.X+rad), int(c.Y+rad))
		theme.RRect(gtx, r, r.Dx()/2, bar)
	}

	// what takes the pointer: the strip, and the handle above it
	area := image.Rect(-dp(8), top-dp(24), width+dp(8), top+sh)
	func() {
		defer op.Offset(image.Pt(0, 0)).Push(gtx.Ops).Pop()
		defer clip.Rect(area).Push(gtx.Ops).Pop()
		t.drag.Add(gtx.Ops)
		event.Op(gtx.Ops, t)
		if t.drag.Dragging() {
			pointer.CursorGrabbing.Add(gtx.Ops)
		} else {
			pointer.CursorGrab.Add(gtx.Ops)
		}
	}()
	y := top + sh + dp(stripBelow)
	if t.failed {
		y += dp(16)
		say := i18n.L("Sorry! Something went wrong. Please try again.")
		ls := labelSize(gtx, th, 15, theme.Regular, say)
		at(gtx, image.Pt(0, y), image.Pt(width, ls.Y), func(gtx C) D { return th.Label(gtx, 15, theme.Regular, cl.Danger, say) })
		y += ls.Y
	}
	return D{Size: image.Pt(width, y)}
}

// lagoon is --dt_color-plt-lagoon-50, and -60 for what is being dragged.
func lagoon(dark bool) (bar, held color.NRGBA) {
	if dark {
		return color.NRGBA{R: 22, G: 153, B: 202, A: 0xff}, color.NRGBA{R: 43, G: 165, B: 206, A: 0xff}
	}
	return color.NRGBA{R: 14, G: 157, B: 211, A: 0xff}, color.NRGBA{R: 4, G: 135, B: 190, A: 0xff}
}
