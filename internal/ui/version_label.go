package ui

import (
	"image"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"

	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// The app's version, small and dim beside Help (Options.ShowVersion; Slack has
// it only in About). A click checks for an update and is answered in the same
// place, for a few seconds.

const versionAnswer = 6 * time.Second

type versionLabel struct {
	btn    widget.Clickable
	pop    updatePopover
	asked  bool      // the check under way is this one's
	answer bool      // its result is on show
	until  time.Time // until then; zero before its first frame
}

// versionText is what the label says at now.
func (a *App) versionText(gtx layout.Context) string {
	u := &a.update
	v := &u.version
	if v.answer {
		if v.until.IsZero() {
			v.until = gtx.Now.Add(versionAnswer)
		}
		if gtx.Now.Before(v.until) {
			gtx.Execute(op.InvalidateCmd{At: v.until})
		} else {
			v.answer = false
		}
	}
	switch c := &u.check; {
	case c.checking:
		return i18n.L(updMenuChecking) + "…"
	case u.info.Tag != "" && u.phase == updDownloading:
		return i18n.L(updateMenuProgress(u.prog))
	case !v.answer || u.info.Tag != "": // the update's own button tells the rest
	case c.pending:
		return i18n.L(updRowOnTheWay)
	case c.err != "":
		return updRowFailed()
	case c.upToDate:
		return i18n.L("Up to date")
	}
	return "v" + strings.TrimPrefix(versionOr(), "v")
}

// versionHint is the card under the label.
func (a *App) versionHint(now time.Time) (title, sub string) {
	st := a.updateStatusAt(now)
	title = AppName + " " + strings.TrimPrefix(versionOr(), "v")
	switch c := &a.update.check; {
	case c.err != "" && !c.checking:
		return title, st.desc
	case a.prefs.UpdateCheckedAt > 0:
		return title, i18n.L("Click to check for updates") + " · " + nsApp.T("Last checked {when}.", "when", agoText(time.Unix(a.prefs.UpdateCheckedAt, 0), now))
	}
	return title, i18n.L("Click to check for updates")
}

// versionClick checks, or goes on with the update there already is.
func (a *App) versionClick() {
	u := &a.update
	switch {
	case u.info.Tag != "" && u.phase == updReady:
		a.openAppUpdateDialog()
	case u.info.Tag != "" && u.phase != updNone && u.phase != updManual:
		a.navUpdateClick()
	default:
		u.version.asked, u.version.answer = true, false
		a.checkForUpdates(false)
	}
}

// layoutVersion draws the label ending at maxX, if it fits after minX.
func (a *App) layoutVersion(gtx layout.Context, minX, maxX, h int) {
	v := &a.update.version
	if !a.opts.ShowVersion || a.opts.CheckUpdate == nil {
		return
	}
	text := a.versionText(gtx)
	const size = 12
	w, bh := a.th.Measure(gtx, size, theme.Regular, text)+2*gtx.Dp(6), gtx.Dp(22)
	if maxX-minX < w {
		v.pop = updatePopover{}
		return
	}
	rect := image.Rect(maxX-w, (h-bh)/2, maxX, (h-bh)/2+bh)
	c := &a.th.C
	fg := theme.Over(theme.WithAlpha(c.ChromeText, 0xb0), a.chromeBase(rect.Min))
	if v.btn.Hovered() {
		fg = c.ChromeText
		paint.FillShape(gtx.Ops, c.ChromeHoverTint, clip.UniformRRect(rect, gtx.Dp(4)).Op(gtx.Ops))
	}
	at(gtx, rect.Min, rect.Size(), func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = gtx.Constraints.Max
		return clickArea(gtx, &v.btn, nil, func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return a.th.Label(gtx, size, theme.Regular, fg, text)
			})
		})
	})
	if clicked(&v.btn) {
		a.versionClick()
	}
	if u := &a.update; v.pop.update(gtx, v.btn.Hovered()) && u.info.Tag == "" { // with an update its button has the card
		title, sub := a.versionHint(gtx.Now)
		a.layoutNavCard(gtx, &v.pop, rect, h, title, sub, "")
	}
}
