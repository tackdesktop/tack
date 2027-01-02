package popups

import (
	"image"

	"gioui.org/layout"

	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/shortcut"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// NewSectionHelp is Slack's ContextualHelpForSectionNavigationModal: the keys that
// leave what Tab goes round.
func NewSectionHelp(h Host) *Modal {
	keys := "F6"
	if shortcut.GOOS == "darwin" {
		keys = i18n.F("{a} or {b}", "a", shortcut.Format("Ctrl+Mod+Left"), "b", shortcut.Format("Ctrl+Mod+Right"))
	}
	lines := []string{
		i18n.F("To go from one section of the window to another, press {keys}", "keys", keys),
		i18n.L("To go through the items of a toolbar, a list or the tabs, use the arrow keys"),
	}
	return NewModal(h, ModalOpts{
		Title: i18n.L("Are you trying to move sections?"),
		Width: 480,
		Body: func(gtx layout.Context) layout.Dimensions {
			th := h.Theme()
			y, w, in := 0, gtx.Constraints.Max.X, dp(gtx, 20)
			for _, l := range lines {
				at(gtx, image.Pt(dp(gtx, 6), y), func(gtx layout.Context) layout.Dimensions {
					return para(gtx, th, 15, 22, theme.Regular, colorsOf(th).Fg, "•", 1)
				})
				d := at(gtx, image.Pt(in, y), func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints = layout.Constraints{Max: image.Pt(w-in, gtx.Constraints.Max.Y)}
					return para(gtx, th, 15, 22, theme.Regular, colorsOf(th).Fg, l, 0)
				})
				y += d.Size.Y + dp(gtx, 8)
			}
			return layout.Dimensions{Size: image.Pt(w, y)}
		},
		Buttons: []*ModalButton{{Label: i18n.L("OK"), Kind: BtnPrimary, Do: func() bool { return true }}},
	})
}
