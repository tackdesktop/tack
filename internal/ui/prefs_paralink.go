package ui

import (
	"image"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"

	"github.com/some-du6e/clack/internal/ui/theme"
)

// paraLink is a paragraph with a link among its words, as Slack writes them.
// Where the sentence (already in the interface's language) doesn't have the
// link's words, the link gets a line of its own.
func (f *prefsForm) paraLink(t, key, link string, do func()) {
	t = pt(t)
	before, after, ok := strings.Cut(t, pt(link))
	if !ok {
		f.para(t)
		f.linkDo(key, link, do)
		return
	}
	gtx, a := f.gtx, f.p.a
	f.record("text", "", t, false, true)
	f.record("link", "link."+key, pt(link), false, true)
	b := f.p.btn("link." + key)
	lh, x := gtx.Dp(22), 0
	run := func(s string, click *widget.Clickable) {
		for _, w := range strings.SplitAfter(s, " ") {
			if w == "" {
				continue
			}
			if x > 0 && x+a.th.Measure(gtx, 15, theme.Regular, strings.TrimRight(w, " ")) > f.w {
				f.y, x = f.y+lh, 0
			}
			n := a.th.Measure(gtx, 15, theme.Regular, w)
			at(gtx, image.Pt(x, f.y), image.Pt(n+1, lh), func(gtx layout.Context) layout.Dimensions {
				if click == nil {
					return a.th.Label(gtx, 15, theme.Regular, a.th.C.Fg, w)
				}
				return clickArea(gtx, click, nil, func(gtx layout.Context) layout.Dimensions {
					return a.th.Label(gtx, 15, theme.Regular, f.p.colors().link, w)
				})
			})
			x += n
		}
	}
	run(before, nil)
	run(pt(link), b)
	run(after, nil)
	if clicked(b) && do != nil {
		do()
		a.Invalidate()
	}
	f.y += lh + gtx.Dp(10)
}
