package messages

import (
	"image"
	"image/color"
	"math"
	"time"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/icons"
	"github.com/some-du6e/clack/internal/ui/popups"
	"github.com/some-du6e/clack/internal/ui/slackc"
	"github.com/some-du6e/clack/internal/ui/slackc/css"
	"github.com/some-du6e/clack/internal/ui/theme"
	"github.com/some-du6e/clack/internal/ui/uipref"
)

// The line under a message that is, or is being, translated: Slack's AiTranslationsBar, after
// the text, the files and the attachments and before the reactions. 13px in the secondary
// colour, at least 24 tall with 4 under it and 4 between its parts.

var translationNS = i18n.NS("ai-translations")

const (
	trFailed = "Something went wrong translating this message \u2013 this may be due to temporary technical issues."
	trWave   = 1600 * time.Millisecond // AiShimmerText: .8s out and back
)

type translationBar struct {
	toggle, more widget.Clickable
	moreTip      popups.TipState
	rect         image.Rectangle // on the row, as of the last frame
}

// translationLine draws it at y, and is how tall it is, 0 for none.
func (r *row) translationLine(gtx layout.Context, y, cw int) int {
	if r.m.Translation == nil || r.rc == nil {
		return 0
	}
	return r.trBar.layout(gtx, r.rc.h, r.rc.th, r.m, y, cw, func(p image.Rectangle) image.Rectangle { return r.inWindow(p.Add(r.col)) })
}

// TranslationLine is that line in a page that draws its messages itself, as Threads.
type TranslationLine struct{ bar translationBar }

// Layout draws it under m, and nothing for one that isn't translated. at is where its menu
// opens in the window.
func (l *TranslationLine) Layout(gtx layout.Context, h popups.Host, m *core.Message, at func() image.Rectangle) layout.Dimensions {
	if m.Translation == nil {
		return layout.Dimensions{}
	}
	w := gtx.Constraints.Max.X
	return layout.Dimensions{Size: image.Pt(w, l.bar.layout(gtx, h, h.Theme(), *m, 0, w, func(image.Rectangle) image.Rectangle { return at() }))}
}

// layout draws m's at y, cw wide, and is how tall it is. in is where a part of it is in the
// window.
func (b *translationBar) layout(gtx layout.Context, h Host, th *theme.Theme, m core.Message, y, cw int, in func(image.Rectangle) image.Rectangle) int {
	t := m.Translation
	c, min, gap := colorsFor(th), dp(gtx, 24), dp(gtx, 4)
	st := textStyle{size: 13, col: c.Muted70, lineH: 16}
	x, tall := 0, min
	put := func(w func(gtx layout.Context) layout.Dimensions) image.Rectangle {
		rec := op.Record(gtx.Ops)
		d := w(gtx)
		call := rec.Stop()
		p := image.Pt(x, y+(min-d.Size.Y)/2)
		if d.Size.Y > min { // it has more than one line
			p.Y, tall = y, d.Size.Y
		}
		placeCall(gtx, call, p.X, p.Y)
		x += d.Size.X + gap
		return image.Rectangle{Min: p, Max: p.Add(d.Size)}
	}
	sign := func(name string, col color.NRGBA) {
		put(func(gtx layout.Context) layout.Dimensions { return icons.Get(name)(gtx, unit.Dp(16), col) })
	}
	say := func(s string, st textStyle) {
		put(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Constraints{Max: image.Pt(max(cw-x, 1), 1<<20)}
			st.maxLines = 6
			return label(gtx, th, st, s)
		})
	}
	switch t.State {
	case core.TranslationPending:
		if !uipref.Get().NoAnimations {
			at := float64(gtx.Now.UnixMilli()%trWave.Milliseconds()) / float64(trWave.Milliseconds())
			st.col.A = uint8(float64(st.col.A) * (.7 + .3*math.Cos(2*math.Pi*at)))
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second / 20)})
		}
		say(translationNS.T("Translating\u2026"), st)
	case core.TranslationDone:
		if b.toggle.Clicked(gtx) {
			if a := h.Core(); a != nil {
				a.ShowTranslation(m.Channel, m.TS, !t.Shown)
			}
		}
		if b.more.Clicked(gtx) {
			h.ShowOverlay(popups.NewTranslationMenu(h, in(b.rect), m))
		}
		sign("sparkles", st.col)
		say(translationNS.T("Translated"), st)
		put(func(gtx layout.Context) layout.Dimensions { // a separator, 2 more on each side
			gtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
			s := st
			s.col = c.PillBorder
			d := label(gtx, th, s, "|")
			return layout.Dimensions{Size: image.Pt(d.Size.X+gap/2, d.Size.Y)}
		})
		put(func(gtx layout.Context) layout.Dimensions {
			s := "See translation"
			if t.Shown {
				s = "See original"
			}
			return b.toggle.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				st := st
				st.col = c.Link
				gtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
				d := label(gtx, th, st, translationNS.T(s))
				if b.toggle.Hovered() {
					slackc.DrawDecoration(gtx.Ops, css.DecoUnderline, st.col, 0, float32(d.Size.Y-d.Baseline), float32(d.Size.X), 13*gtx.Metric.PxPerSp)
				}
				defer clip.Rect{Max: d.Size}.Push(gtx.Ops).Pop()
				pointer.CursorPointer.Add(gtx.Ops)
				return d
			})
		})
		b.rect = put(func(gtx layout.Context) layout.Dimensions {
			box := image.Pt(dp(gtx, 20), dp(gtx, 20))
			d := b.more.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				if b.more.Hovered() || gtx.Focused(&b.more) {
					defer clip.UniformRRect(image.Rectangle{Max: box}, dp(gtx, 4)).Push(gtx.Ops).Pop()
					fill(gtx.Ops, image.Rectangle{Max: box}, c.Hover)
				}
				at(gtx, (box.X-dp(gtx, 16))/2, (box.Y-dp(gtx, 16))/2, func(gtx layout.Context) layout.Dimensions {
					return icons.Get("caret-down")(gtx, unit.Dp(16), st.col)
				})
				defer clip.Rect{Max: box}.Push(gtx.Ops).Pop()
				pointer.CursorPointer.Add(gtx.Ops)
				return layout.Dimensions{Size: box}
			})
			popups.Tooltip(gtx, th, &b.moreTip, b.more.Hovered(), d.Size, popups.Above, translationNS.T("More actions"), "")
			return d
		})
	case core.TranslationNothing:
		sign("info", c.Link)
		say(translationNS.T("Nothing to translate here."), st)
	case core.TranslationOff:
		sign("info", c.Link)
		say(i18n.L("Your organization turned translation off."), st)
	default:
		sign("warning", c.FailedText)
		say(translationNS.T(trFailed), st)
	}
	return tall + gap
}

// inWindow is where p, on the row, is in the window.
func (r *row) inWindow(p image.Rectangle) image.Rectangle {
	if s := r.rc.list; s != nil {
		for i, it := range s.items {
			if it.kind == itMsg && s.rows[it.key] == r && i < len(s.pos) {
				return p.Add(s.origin.Add(image.Pt(0, s.pos[i])))
			}
		}
	}
	at := r.rc.origin(image.Point{})
	return image.Rectangle{Min: at, Max: at}
}
