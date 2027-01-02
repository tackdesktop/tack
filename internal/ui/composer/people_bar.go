package composer

import (
	"image"
	"image/color"
	"time"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/icons"
	"github.com/some-du6e/clack/internal/ui/popups"
	"github.com/some-du6e/clack/internal/ui/uipref"
)

// The bars about who reads a direct message (boot-shared gGCe's rules, in
// their order; the texts are ContextBarDndText's, ContextBarOutOfOffice's and
// ContextBarTimeZoneContent's):
//
//   - their notifications are paused (before the scheduled messages' bar);
//   - they are out of office, until when, and the link to their profile; in a
//     group, who of them is;
//   - it is night where they are (22:00 to 08:00 in another time zone).
//
// They show in a thread of the conversation too.

var (
	messagesNS = i18n.NS("messages")
	rimetoNS   = i18n.NS("rimeto_user_profile")
)

// peopleBar is the link of these bars, and its tooltip.
type peopleBar struct {
	link widget.Clickable
	tip  popups.TipState
}

// PeopleLink is the link of the bar about who reads this (tests).
func (c *Composer) PeopleLink() *widget.Clickable { return &c.pbar.link }

// pausedBar is the bar of somebody whose notifications are paused.
func (c *Composer) pausedBar(gtx layout.Context) layout.Dimensions {
	u, ok := c.partner()
	if !ok {
		return layout.Dimensions{}
	}
	now := time.Now()
	popups.WantDND(c.h, u, now)
	if !c.api.a.MemberInDND(u.ID, now) {
		return layout.Dimensions{}
	}
	nextMinute(gtx, now)
	return c.bar(gtx, "notifications-dnd-filled", messagesNS.RT("{member} has <strong>paused their notifications</strong>", "member", u.Name), nil, nil)
}

// awayBar is the bar of who is out of office.
func (c *Composer) awayBar(gtx layout.Context) layout.Dimensions {
	if c.api.a == nil {
		return layout.Dimensions{}
	}
	now := time.Now()
	us := c.api.a.AwayIn(c.ch, now)
	if len(us) == 0 {
		return layout.Dimensions{}
	}
	nextMinute(gtx, now)
	if cv, ok := c.api.conv(c.ch); ok && cv.Kind == "im" {
		for c.pbar.link.Clicked(gtx) {
			c.h.OpenProfile(image.Point{}, us[0].ID)
		}
	}
	parts, rest := awayText(us, c.ch, c.api.a, now)
	return c.bar(gtx, "inactive", parts, &c.pbar.link, rest)
}

// awayText is ContextBarOutOfOffice's sentence about us, and the names its
// link stands for.
func awayText(us []core.User, ch string, a *core.App, now time.Time) (parts []i18n.Part, rest []string) {
	if cv, ok := a.Conv(ch); ok && cv.Kind == "im" {
		if us[0].StatusExp <= 0 {
			return rimetoNS.RT("<strong>{dmMemberName}</strong> is currently <strong>out of office</strong>. They may not respond until they return. <Link>See more</Link>",
				"dmMemberName", us[0].Name), nil
		}
		return rimetoNS.RT("<strong>{dmMemberName}</strong> is currently <strong>out of office until {oooReturnDate}</strong>. They may not respond until they return. <Link>See more</Link>",
			"dmMemberName", us[0].Name, "oooReturnDate", popups.ReturnDate(time.Unix(us[0].StatusExp, 0), now)), nil
	}
	switch len(us) {
	case 1:
		return rimetoNS.RT("<strong>{firstMemberName}</strong> has their status set to <strong>out of office</strong>.", "firstMemberName", us[0].Name), nil
	case 2:
		return rimetoNS.RT("<strong>{firstMemberName}</strong> and <strong>{secondMemberName}</strong> have their status set to <strong>out of office.</strong>",
			"firstMemberName", us[0].Name, "secondMemberName", us[1].Name), nil
	}
	for _, u := range us[2:] {
		rest = append(rest, u.Name)
	}
	return rimetoNS.RT("<strong>{firstTwoMemberNames}</strong> and <Link>{restOfOooMembersCount} others</Link> have their status set to <strong>out of office.</strong>",
		"firstTwoMemberNames", us[0].Name+", "+us[1].Name, "restOfOooMembersCount", len(rest)), rest
}

// clockBar is the bar of somebody for whom it is night.
func (c *Composer) clockBar(gtx layout.Context) layout.Dimensions {
	u, ok := c.partner()
	if !ok || u.TZ == "" && u.TZOffset == 0 {
		return layout.Dimensions{}
	}
	now := time.Now()
	t := now.In(schedMemberLoc(u))
	if !nightFor(t, now.In(schedMemberLoc(c.api.a.Self()))) {
		return layout.Dimensions{}
	}
	nextMinute(gtx, now)
	return c.bar(gtx, "clock", nightText(u.Name, t, uipref.Get().Time24), nil, nil)
}

func nightText(name string, t time.Time, h24 bool) []i18n.Part {
	parts := messagesNS.RT("It’s {time} for {member}", "time", i18n.Time(i18n.Locale(), t, h24, false), "member", name)
	for i := range parts {
		if parts[i].Arg == "time" {
			parts[i].Tag = "strong"
		}
	}
	return parts
}

// nightFor is whether t, somebody's clock, says it is night (22:00 to 08:00)
// while mine, the viewer's, says another time.
func nightFor(t, mine time.Time) bool {
	_, a := t.Zone()
	_, b := mine.Zone()
	return a != b && (t.Hour() >= 22 || t.Hour() < 8)
}

func (c *Composer) partner() (core.User, bool) {
	if c.api.a == nil {
		return core.User{}, false
	}
	return c.api.a.Partner(c.ch)
}

// nextMinute draws again when the clock changes: a pause ends, somebody
// returns, a day begins.
func nextMinute(gtx layout.Context, now time.Time) {
	gtx.Execute(op.InvalidateCmd{At: now.Truncate(time.Minute).Add(time.Minute)})
}

// bar is .p-context_bar_v2 with an icon and a sentence, whose link, if it has
// one, is link's: the soft foreground fill, top corners 8px, padding 12px, the
// icon (16px, 12px before the text, 1px down) and .p-context_bar_v2__content
// (13/18). Its 6px filler runs under the composer's top edge. rest are names
// shown over the link.
func (c *Composer) bar(gtx layout.Context, icon string, parts []i18n.Part, link *widget.Clickable, rest []string) layout.Dimensions {
	return c.barOn(gtx, withAlpha(c.h.Theme().C.Fg, 0x0f), icon, parts, link, rest) // --sk_foreground_soft_solid over the base
}

// barOn is bar with another fill.
func (c *Composer) barOn(gtx layout.Context, fill color.NRGBA, icon string, parts []i18n.Part, link *widget.Clickable, rest []string) layout.Dimensions {
	th := c.h.Theme()
	fill = th.OnBg(fill) // as a browser blends it
	w := gtx.Constraints.Max.X
	pad := gtx.Dp(12)
	st := textStyle{Size: 13, LineHeight: 18, Color: th.C.Fg}
	tx := pad + gtx.Dp(16) + gtx.Dp(12)
	tw := max(w-tx-pad, 1)
	lh := gtx.Sp(18)

	m := op.Record(gtx.Ops)
	x, y := 0, 0
	put := func(width int, blank bool, draw func(gtx layout.Context)) {
		if x > 0 && x+width > tw && !blank {
			x, y = 0, y+lh
		}
		off := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
		draw(gtx)
		off.Pop()
		x += width
	}
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(1<<20, lh)}
	for _, p := range parts {
		s := st
		if p.Tag == "strong" || p.Class == "bold" {
			s.Weight = font.Bold
		}
		if p.Tag != "link" || link == nil {
			for _, wd := range richWords(p.Text) {
				wm := op.Record(gtx.Ops)
				d := label(g, th.Shaper, s, wd)
				call := wm.Stop()
				put(d.Size.X, wd == " ", func(gtx layout.Context) { call.Add(gtx.Ops) })
			}
			continue
		}
		s.Color = th.C.Link
		lm := op.Record(gtx.Ops)
		lg := g
		lg.Constraints.Max.X = tw
		s.MaxLines = 1
		d := link.Layout(lg, func(gtx layout.Context) layout.Dimensions {
			pointer.CursorPointer.Add(gtx.Ops)
			return label(gtx, th.Shaper, s, p.Text)
		})
		call := lm.Stop()
		put(d.Size.X, false, func(gtx layout.Context) {
			call.Add(gtx.Ops)
			if len(rest) > 0 {
				c.pbar.tip.MaxWidth = 200
				popups.Tooltip(gtx, th, &c.pbar.tip, link.Hovered(), d.Size, popups.Above, i18n.Listify(rest, false), "")
			}
		})
	}
	call := m.Stop()
	H := y + lh + 2*pad

	rr := clip.RRect{Rect: image.Rect(0, 0, w, H+gtx.Dp(6)), NW: gtx.Dp(8), NE: gtx.Dp(8)}
	paint.FillShape(gtx.Ops, fill, rr.Op(gtx.Ops))
	off := op.Offset(image.Pt(pad, pad+gtx.Dp(1))).Push(gtx.Ops)
	icons.Get(icon)(gtx, unit.Dp(16), th.C.FgMuted)
	off.Pop()
	off = op.Offset(image.Pt(tx, pad)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	off.Pop()
	return layout.Dimensions{Size: image.Pt(w, H)}
}
