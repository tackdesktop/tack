package huddleui

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"log"
	"math"
	"slices"
	"sync"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/huddle/backdrop"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/aloud"
	"github.com/some-du6e/clack/internal/ui/icons"
	"github.com/some-du6e/clack/internal/ui/popups"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// Video background (HuddleBackgroundPickerDialog, boot-render build 1798548199), in
// the camera's menu: "Choose a video background" over "Pick an image or upload your
// own", with
//
//   - your camera as the others see it, 240px square with 20px around, or your
//     picture (115px on black) while it is off; not in a window under 500px tall;
//   - the choices, in columns of at least 90px with 12px between them and 20px
//     around, 250px tall before they scroll: an 80px square (12px corners, a 2px
//     white edge, jade and a tick on the one picked) over its name, 12px bold;
//   - "Upload image" at the left, "Remove image" while yours is picked, and "Set
//     Background" at the right.
//
// A click puts it on the camera at once, as there, and the button closes. Slack's own
// pictures are Slack's: these are drawn by backdrop, and yours stay for the next time.

// Backgrounds is where the pictures you add are kept (the ui root sets it, and
// huddle.BackgroundPicture).
var Backgrounds backdrop.Store

const (
	bgCell  = 100 // .option
	bgThumb = 80
	bgPad   = 20
	bgGap   = 12
	bgMost  = 250
	bgLive  = 240
)

type backgroundPicker struct {
	c    *Controller
	s    *huddle.Session
	from *huddle.Booth // a clip's recorder, in a huddle's place
	h    popups.Host
	m    *popups.Modal
	keys []string // "", "blur" and the pictures, as they are shown
	pick string
	busy bool // a file is being read
	winH int

	clicks map[string]*widget.Clickable
	thumbs map[string]paint.ImageOp
	list   layout.List
	vids   videoOps
}

func backgroundName(key string) string {
	switch key {
	case "":
		return i18n.L("None")
	case "blur":
		return i18n.Own("Blur", "Desfoque")
	case "DUSK":
		return i18n.Own("Dusk", "Entardecer")
	case "SEA":
		return i18n.Own("Sea", "Mar")
	case "FOREST":
		return i18n.Own("Forest", "Floresta")
	case "SAND":
		return i18n.Own("Sand", "Areia")
	case "NIGHT":
		return i18n.Own("Night", "Noite")
	case "PAPER":
		return i18n.Own("Paper", "Papel")
	}
	return i18n.Own("Your image", "Sua imagem")
}

// pickBackground opens it on ph, the window the menu is in.
func (c *Controller) pickBackground(s *huddle.Session, ph popups.Host) {
	c.openBackgrounds(&backgroundPicker{c: c, s: s, h: ph, clicks: map[string]*widget.Clickable{}, thumbs: map[string]paint.ImageOp{}})
}

// pickClipBackground opens it over a clip's recorder.
func (c *Controller) pickClipBackground(ph popups.Host, from *huddle.Booth) {
	b := &backgroundPicker{c: c, h: ph, from: from, clicks: map[string]*widget.Clickable{}, thumbs: map[string]paint.ImageOp{}}
	c.openBackgrounds(b)
}

func (c *Controller) openBackgrounds(b *backgroundPicker) {
	ph := b.h
	b.list.Axis = layout.Vertical
	e := c.videoEffect()
	b.pick, _ = e.Picture()
	if e == huddle.VideoEffectBlur {
		b.pick = "blur"
	}
	b.load()
	file := &popups.ModalButton{Kind: popups.BtnOutline, Left: true, Loading: func() bool { return b.busy }}
	file.Do = func() bool {
		if backdrop.IsYours(b.pick) {
			b.remove()
		} else {
			b.upload()
		}
		return false
	}
	set := &popups.ModalButton{Label: i18n.L("Set Background"), Kind: popups.BtnPrimary, Do: func() bool { return true }}
	b.m = popups.NewModal(ph, popups.ModalOpts{
		Title:    i18n.L("Choose a video background"),
		Subtitle: i18n.L("Pick an image or upload your own"),
		Flush:    true, Border: true, FooterPad: 12,
		Body:    b.layout,
		Buttons: []*popups.ModalButton{file, set}, AutoFocus: set,
		Prepare: func(gtx C) {
			b.winH = gtx.Constraints.Max.Y
			file.Label, file.Icon, file.Kind = i18n.L("Upload image"), "image", popups.BtnOutline
			if backdrop.IsYours(b.pick) {
				file.Label, file.Icon, file.Kind = i18n.L("Remove image"), "close", popups.BtnDanger
			}
			if b.from == nil && b.s != b.c.Session() || b.from != nil && !b.c.ClipOpen() { // the huddle, or the recorder, is over
				b.m.Dismiss()
			}
			for _, k := range b.keys {
				if b.click(k).Clicked(gtx) {
					b.choose(k)
				}
			}
		},
	})
	ph.ShowOverlay(b.m)
}

func (b *backgroundPicker) click(key string) *widget.Clickable {
	if b.clicks[key] == nil {
		b.clicks[key] = new(widget.Clickable)
	}
	return b.clicks[key]
}

// load lists the choices and makes the pictures small, off the window's goroutine.
func (b *backgroundPicker) load() {
	keys := append([]string{"", "blur"}, backdrop.Made...)
	yours := Backgrounds.Yours()
	b.keys = append(keys, yours...)
	if b.pick != "" && !slices.Contains(b.keys, b.pick) { // its file is gone
		b.pick = "blur"
	}
	var need []string
	for _, k := range b.keys[2:] {
		if _, ok := b.thumbs[k]; !ok {
			need = append(need, k)
		}
	}
	go func() {
		for _, k := range need {
			img, err := Backgrounds.Thumb(k, 2*bgThumb, 2*bgThumb)
			if err != nil {
				continue
			}
			b.post(func() { b.thumbs[k] = paint.NewImageOp(img) })
		}
	}()
}

// post runs f on the goroutine of the window it is in.
func (b *backgroundPicker) post(f func()) {
	if w, ok := b.h.(winHost); ok {
		w.post(f)
		return
	}
	b.c.post(func() { f(); b.h.Invalidate() })
}

func (b *backgroundPicker) choose(key string) {
	b.pick = key
	e := huddle.VideoEffectPicture(key)
	switch key {
	case "":
		e = huddle.VideoEffectNone
	case "blur":
		e = huddle.VideoEffectBlur
	}
	b.c.keepVideoEffect(e)
	b.h.Invalidate()
}

func (b *backgroundPicker) upload() {
	if popups.PickFiles == nil || b.busy {
		return
	}
	b.busy = true
	go func() {
		key := ""
		fs, err := popups.PickFiles("image/*", false)
		if err == nil && len(fs) > 0 {
			key, err = Backgrounds.Add(bytes.NewReader(fs[0].Data))
		}
		b.post(func() {
			b.busy = false
			switch {
			case errors.Is(err, backdrop.ErrNotPicture):
				b.h.Toast(i18n.L("That file isn’t an image that can be read."))
			case err != nil:
				log.Printf("background picture: %v", err)
				b.h.Toast(i18n.L("Couldn’t add that image. Try another one."))
			case key != "":
				b.choose(key)
				b.load()
				b.list.Position = layout.Position{First: 1 << 20, BeforeEnd: false} // the new one is the last
			}
		})
	}()
}

func (b *backgroundPicker) remove() {
	key := b.pick
	b.choose("blur") // the room isn't shown until you say so
	if err := Backgrounds.Remove(key); err != nil {
		log.Printf("background picture: %v", err)
	}
	delete(b.thumbs, key)
	b.load()
}

func (b *backgroundPicker) layout(gtx C) D {
	th := b.h.Theme()
	cl := popups.ColorsOf(th)
	dp := gtx.Dp
	width := gtx.Constraints.Max.X
	y := 0
	if b.tall(gtx) {
		y += dp(bgPad)
		live := dp(bgLive)
		at(gtx, image.Pt((width-live)/2, y), image.Pt(live, live), func(gtx C) D { b.live(gtx, th, live); return D{} })
		y += live + dp(bgPad)
	}
	pad, gap := dp(bgPad), dp(bgGap)
	cols := max(1, (width-2*pad+gap)/(dp(90)+gap))
	cellW := (width - 2*pad - (cols-1)*gap) / cols
	lineH := dp(12)*3/2 + dp(4)
	cellH := dp(8+bgThumb+8) + lineH + dp(8)
	rows := (len(b.keys) + cols - 1) / cols
	all := 2*pad + rows*cellH + (rows-1)*gap
	h := min(all, dp(bgMost))
	at(gtx, image.Pt(0, y), image.Pt(width, h), func(gtx C) D {
		gtx.Constraints = layout.Exact(image.Pt(width, h))
		defer clip.Rect{Max: image.Pt(width, h)}.Push(gtx.Ops).Pop()
		return b.list.Layout(gtx, rows, func(gtx C, r int) D {
			top, rowH := 0, cellH+gap
			if r == 0 {
				top, rowH = pad, rowH+pad
			}
			if r == rows-1 {
				rowH += pad - gap
			}
			for i := r * cols; i < min((r+1)*cols, len(b.keys)); i++ {
				x := pad + (i-r*cols)*(cellW+gap) + (cellW-dp(bgCell))/2
				sz := image.Pt(dp(bgCell), cellH)
				at(gtx, image.Pt(x, top), sz, func(gtx C) D { return b.option(gtx, th, cl, b.keys[i], sz) })
			}
			return D{Size: image.Pt(width, rowH)}
		})
	})
	return D{Size: image.Pt(width, y+h)}
}

// tall reports whether the camera fits over the choices.
func (b *backgroundPicker) tall(gtx C) bool { return b.winH >= gtx.Dp(500) }

func (b *backgroundPicker) option(gtx C, th *theme.Theme, cl *popups.Colors, key string, sz image.Point) D {
	dp := gtx.Dp
	picked := b.pick == key
	return button(gtx, b.click(key), sz, func(gtx C, hov bool) {
		if hov {
			theme.RRect(gtx, image.Rectangle{Max: sz}, dp(12), cl.BgHover)
		}
	}, func(gtx C) D {
		d := dp(bgThumb)
		at(gtx, image.Pt((sz.X-d)/2, dp(8)), image.Pt(d, d), func(gtx C) D {
			box := image.Rectangle{Max: image.Pt(d, d)}
			ring, edge := color.NRGBA{A: 0x1a}, hudWhite
			if picked {
				ring, edge = bgJade10, bgJade50
			}
			theme.RRect(gtx, box.Inset(-max(1, dp(1))), dp(13), ring)
			switch key {
			case "":
				theme.RRect(gtx, box, dp(12), cl.BgAlt)
				b.face(gtx, th, cl.Fg, "disable", i18n.L("None"), box.Max)
			case "blur":
				cover(gtx, blurOp(), box.Max, dp(12))
				b.face(gtx, th, hudWhite, "window-gradient", i18n.Own("Blur", "Desfoque"), box.Max)
			default:
				if img, ok := b.thumbs[key]; ok {
					cover(gtx, img, box.Max, dp(12))
				} else {
					theme.RRect(gtx, box, dp(12), cl.BgAlt)
				}
			}
			theme.Border(gtx, box, dp(12), dp(2), edge)
			if picked {
				s := dp(20)
				at(gtx, image.Pt(d-dp(4)-s, dp(4)), image.Pt(s, s), func(gtx C) D {
					theme.RRect(gtx, image.Rect(0, 0, s, s).Inset(dp(1)), dp(5), hudWhite)
					return icons.GetSlack("real-checkbox-checked")(gtx, 20, bgJade50)
				})
			}
			return D{Size: box.Max}
		})
		name := ellipsize(gtx, th, 12, theme.Bold, backgroundName(key), sz.X)
		ls := labelSize(gtx, th, 12, theme.Bold, name)
		at(gtx, image.Pt((sz.X-ls.X)/2, dp(8+bgThumb+8+4)), ls, func(gtx C) D { return th.Label(gtx, 12, theme.Bold, cl.Fg, name) })
		aloud.Chosen(gtx.Ops, sz, picked)
		aloud.Part(gtx.Ops, sz, backgroundName(key))
		return D{Size: sz}
	})
}

// face is an icon over a word, in the middle of sz.
func (b *backgroundPicker) face(gtx C, th *theme.Theme, col color.NRGBA, icon, word string, sz image.Point) {
	size := unit.Sp(15)
	if labelSize(gtx, th, 15, theme.Bold, word).X > sz.X-gtx.Dp(8) {
		size = 13
	}
	s, gap := gtx.Dp(20), gtx.Dp(4)
	word = ellipsize(gtx, th, size, theme.Bold, word, sz.X-gtx.Dp(6))
	ls := labelSize(gtx, th, size, theme.Bold, word)
	y := (sz.Y - s - gap - ls.Y) / 2
	at(gtx, image.Pt((sz.X-s)/2, y), image.Pt(s, s), func(gtx C) D { return icons.GetSlack(icon)(gtx, 20, col) })
	at(gtx, image.Pt((sz.X-ls.X)/2, y+s+gap), ls, func(gtx C) D { return th.Label(gtx, size, theme.Bold, col, word) })
}

// live is your camera as it goes out, or your picture.
func (b *backgroundPicker) live(gtx C, th *theme.Theme, d int) {
	sz := image.Pt(d, d)
	if b.from != nil {
		if f := b.from.Frame(); f.Img != nil && !b.from.Screen().State.Sharing() {
			cover(gtx, b.vids.frame("clip", f.Img, f.Seq), sz, gtx.Dp(8))
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second / 30)})
			return
		}
	} else if b.s.State().Camera.State == huddle.CameraOn {
		if img, ok := b.vids.get(b.s, huddle.SelfVideoKey); ok {
			cover(gtx, img, sz, gtx.Dp(8))
			return
		}
	}
	theme.RRect(gtx, image.Rectangle{Max: sz}, gtx.Dp(8), color.NRGBA{A: 255})
	a := gtx.Dp(115)
	at(gtx, image.Pt((d-a)/2, (d-a)/2), image.Pt(a, a), func(gtx C) D {
		avatar(gtx, th, b.c.h.Images(), b.c.avatarURL(b.c.selfID(), a), image.Pt(a, a), gtx.Dp(12))
		return D{}
	})
}

var bgJade50, bgJade10 = color.NRGBA{R: 32, G: 162, B: 113, A: 255}, color.NRGBA{R: 165, G: 237, B: 206, A: 255}

// blurOp is the Blur choice's gradient: lagoon 30, jade 40 and cilantro 50 from near
// the top of the middle.
var blurOp = sync.OnceValue(func() paint.ImageOp {
	const d = 2 * bgThumb
	stops := [3][3]float64{{54, 197, 240}, {46, 182, 125}, {55, 158, 21}}
	ends := [3]float64{0, .5206, .9219}
	img := image.NewRGBA(image.Rect(0, 0, d, d))
	for y := range d {
		for x := range d {
			r := math.Hypot((float64(x)+.5)/d-.5, (float64(y)+.5)/d-.0885) / .9115
			i := 0
			if r > ends[1] {
				i = 1
			}
			t := min(1, (r-ends[i])/(ends[i+1]-ends[i]))
			var c [3]uint8
			for k := range c {
				c[k] = uint8(stops[i][k] + (stops[i+1][k]-stops[i][k])*t + .5)
			}
			img.SetRGBA(x, y, color.RGBA{R: c[0], G: c[1], B: c[2], A: 255})
		}
	}
	return paint.NewImageOp(img)
})
