package popups

import (
	"encoding/json"
	"image"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/richview"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// pfAway is the box of somebody who is out of office (OutOfOffice, boot-shared
// IgE9), on their card and in their profile, where the status line would be: a
// boxed c-alert at level info whose icon is the status emoji (medium, 10px
// before the heading), "{statusText} until {returningDate}", and under it (8px)
// their automatic reply, cut at 130 characters on the card, whose "See more"
// opens the profile, and at 700 in the profile. The viewer's own, in the
// profile, has a pencil that edits the status.
type pfAway struct {
	edit widget.Clickable
	open bool // the whole reply shows
	raw  string
	app  *core.App
	doc  richtext.Doc
	v    *richview.View
	cut  struct{ more, open bool } // how v was made
	gen  uint64
}

const (
	pfAwayCard    = 130
	pfAwayProfile = 700
	pfAwayLines   = 5
	pfAwayMore    = "tack:reply" // the link's address, never followed
)

// pfAwayText is the heading.
func pfAwayText(u core.User, now time.Time) string {
	s := pfUnescape(u.StatusText)
	if u.StatusExp <= 0 {
		return s
	}
	return nsProfile.T("{statusText} until {returningDate}", "statusText", s, "returningDate", actOOODate(time.Unix(u.StatusExp, 0), now))
}

// layout draws the box as wide as gtx allows. more is what "See more" does (nil:
// it shows the rest here), and edit what the pencil does (nil: there is none).
func (b *pfAway) layout(gtx layout.Context, h Host, th *theme.Theme, cl *Colors, u core.User, more, edit func()) layout.Dimensions {
	for b.edit.Clicked(gtx) {
		if edit != nil {
			edit()
		}
	}
	w := gtx.Constraints.Max.X
	px, py := dp(gtx, 16)+1, dp(gtx, 12)+1 // with the alert's clear border
	tx := px + dp(gtx, 20) + dp(gtx, 10)
	tw := maxInt(1, w-tx-px)
	call, d := record(gtx, func(gtx layout.Context) layout.Dimensions {
		hw := tw
		if edit != nil {
			hw = maxInt(1, tw-dp(gtx, 28))
			at(gtx, image.Pt(tw-dp(gtx, 20), dp(gtx, 1)), func(gtx layout.Context) layout.Dimensions {
				return clickBox(gtx, &b.edit, nil, func(gtx layout.Context) layout.Dimensions { return icon(gtx, "edit", 20, cl.Link) })
			})
		}
		gtx.Constraints = layout.Constraints{Max: image.Pt(hw, 1<<20)}
		y := para(gtx, th, 15, 22, theme.Bold, cl.Fg, pfAwayText(u, gtx.Now), 0).Size.Y
		if v := b.reply(h, u, more != nil); v != nil {
			y += dp(gtx, 8)
			y += at(gtx, image.Pt(0, y), func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints = layout.Constraints{Max: image.Pt(tw, 1<<20)}
				return v.Layout(gtx, RichStyle(h), pfAwayLinks{topicHandler{h}, b, more})
			}).Size.Y
		}
		return layout.Dimensions{Size: image.Pt(tw, y)}
	})
	H := d.Size.Y + 2*py
	rrect(gtx, image.Rect(0, 0, w, H), dp(gtx, 8), tokSurfHgl1.of(th))
	at(gtx, image.Pt(px, py+dp(gtx, 1)), func(gtx layout.Context) layout.Dimensions { return pfStatusEmoji(gtx, h, u, 20) })
	at(gtx, image.Pt(tx, py), func(gtx layout.Context) layout.Dimensions {
		call.Add(gtx.Ops)
		return d
	})
	return layout.Dimensions{Size: image.Pt(w, H)}
}

// reply is the automatic reply's view, nil for none.
func (b *pfAway) reply(h Host, u core.User, card bool) *richview.View {
	a := h.Core()
	if u.OOOMessage == "" || a == nil || RichStyle == nil {
		return nil
	}
	if b.raw != u.OOOMessage || b.app != a {
		b.raw, b.app, b.v, b.open = u.OOOMessage, a, nil, false
		b.doc = richtext.FromMessage(a.S, &slack.Message{Blocks: json.RawMessage(u.OOOMessage)})
	}
	if len(b.doc.Blocks) == 0 {
		return nil
	}
	cut, gen := struct{ more, open bool }{card, b.open}, i18n.Gen()
	if b.v == nil || b.cut != cut || b.gen != gen {
		b.cut, b.gen = cut, gen
		n, label := pfAwayProfile, i18n.L("Show more")
		if card {
			n, label = pfAwayCard, nsProfile.T("See more")
		}
		d := b.doc
		d.Blocks = richview.Cut(d.Blocks, n, pfAwayLines, b.open, label, pfAwayMore)
		b.v = richview.New(d, richview.Options{NoHoverCards: true, NoOuterMargins: true})
	}
	return b.v
}

// pfAwayLinks are the reply's links: the box's own, and the others as in a
// channel's topic.
type pfAwayLinks struct {
	topicHandler
	b    *pfAway
	more func()
}

func (l pfAwayLinks) OpenURL(u string) { l.follow(u, l.topicHandler.OpenURL) }

func (l pfAwayLinks) OpenMrkdwnLink(u, text string) {
	l.follow(u, func(u string) { l.topicHandler.OpenMrkdwnLink(u, text) })
}

func (l pfAwayLinks) follow(u string, other func(string)) {
	switch {
	case u != pfAwayMore:
		other(u)
	case l.more != nil:
		l.more()
	default:
		l.b.open = !l.b.open
		l.h.Invalidate()
	}
}
