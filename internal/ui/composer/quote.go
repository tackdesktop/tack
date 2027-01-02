package composer

import (
	"encoding/json"
	"image"
	"strings"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/icons"
	"github.com/some-du6e/clack/internal/ui/popups"
)

// Answering a message with a quote of it, where the service has that instead
// of threads: the bar over the box says what is being answered.

var nsQuote = i18n.NS("quote")

type quoting struct {
	ts, who, text string
}

// quoteMost is how much of a message its quote has.
const quoteMost = 200

// Quote has the next message answer m. The caret goes to the box.
func (c *Composer) Quote(m core.Message) {
	if c.noDraft() || c.ts != "" {
		return
	}
	q := &quoting{ts: m.TS, who: m.Username}
	if c.api.a != nil {
		if u, ok := c.api.a.User(m.User); ok {
			q.who = u.Name
		}
	}
	text := []rune(strings.TrimSpace(popups.MessageText(m)))
	if len(text) > quoteMost {
		text = append(text[:quoteMost], '…')
	}
	if q.text = string(text); q.text == "" {
		q.text = nsQuote.T("Attachment")
	}
	c.att.setAnswer(q)
	c.quoted = true
	c.Focus()
	c.h.Invalidate()
}

// answersOf is the message a draft answers, nil for none.
func answersOf(d core.Draft) *quoting {
	ts, who, text := slack.Quoted(d.Blocks)
	if ts == "" {
		return nil
	}
	return &quoting{ts: ts, who: who, text: text}
}

// block is q as a message, or a draft, has it. Nil for none.
func (q *quoting) block() json.RawMessage {
	if q == nil {
		return nil
	}
	return slack.QuoteBlock(q.ts, q.who, q.text)
}

// same is whether q and o are the same message's.
func (q *quoting) same(o *quoting) bool { return q == o || q != nil && o != nil && *q == *o }

// answer is the message the draft answers, nil for none.
func (a *attachments) answer() *quoting {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.quote
}

// setAnswer has the draft answer q (nil: nothing).
func (a *attachments) setAnswer(q *quoting) {
	a.mu.Lock()
	same := a.quote.same(q)
	a.quote = q
	a.mu.Unlock()
	if !same {
		a.h.Invalidate()
		a.notify()
	}
}

// takeAnswer is what the message being sent answers, which leaves the draft.
func (a *attachments) takeAnswer() *quoting {
	a.mu.Lock()
	defer a.mu.Unlock()
	q := a.quote
	a.quote = nil
	return q
}

func (c *Composer) layoutQuoteBar(gtx layout.Context) layout.Dimensions {
	q := c.att.answer()
	if c.quoteOff.Clicked(gtx) {
		c.att.setAnswer(nil)
	}
	if q == nil {
		return layout.Dimensions{}
	}
	th := c.h.Theme()
	w, pad := gtx.Constraints.Max.X, gtx.Dp(12)
	h := gtx.Dp(56)
	rr := clip.RRect{Rect: image.Rect(0, 0, w, h+gtx.Dp(6)), NW: gtx.Dp(8), NE: gtx.Dp(8)}
	paint.FillShape(gtx.Ops, withAlpha(th.C.Fg, 0x0f), rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, th.C.Accent, clip.UniformRRect(image.Rect(pad, gtx.Dp(10), pad+gtx.Dp(4), h-gtx.Dp(10)), gtx.Dp(2)).Op(gtx.Ops))
	side := gtx.Dp(28)
	x := pad + gtx.Dp(14)
	line := func(y int, st textStyle, s string) {
		defer op.Offset(image.Pt(x, y)).Push(gtx.Ops).Pop()
		g := gtx
		g.Constraints = layout.Constraints{Max: image.Pt(max(w-x-pad-side-gtx.Dp(8), 1), gtx.Dp(18))}
		defer clip.Rect{Max: g.Constraints.Max}.Push(gtx.Ops).Pop()
		label(g, th.Shaper, st, s)
	}
	line(gtx.Dp(10), textStyle{Size: 13, LineHeight: 18, Color: th.C.Fg, Weight: font.Bold}, nsQuote.T("Replying to {name}", "name", q.who))
	line(gtx.Dp(28), textStyle{Size: 13, LineHeight: 18, Color: th.C.FgMuted}, strings.Join(strings.Fields(q.text), " "))
	func() {
		defer op.Offset(image.Pt(w-pad-side, (h-side)/2)).Push(gtx.Ops).Pop()
		g := gtx
		g.Constraints = layout.Exact(image.Pt(side, side))
		c.quoteOff.Layout(g, func(gtx layout.Context) layout.Dimensions {
			pointer.CursorPointer.Add(gtx.Ops)
			if c.quoteOff.Hovered() {
				paint.FillShape(gtx.Ops, withAlpha(th.C.Fg, 0x14), clip.UniformRRect(image.Rectangle{Max: gtx.Constraints.Max}, gtx.Dp(6)).Op(gtx.Ops))
			}
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return icons.Get("close")(gtx, unit.Dp(16), th.C.FgMuted)
			})
		})
	}()
	return layout.Dimensions{Size: image.Pt(w, h)}
}
