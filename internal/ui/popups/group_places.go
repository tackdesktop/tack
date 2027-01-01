package popups

import (
	"image"

	"gioui.org/layout"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// What the user group dialogs are where each group is in a part of the workspace
// (core.GroupsInPlaces; Tack's: a team of Teams): the part is chosen where there are
// several, and there is no handle, no default channels and no section.

// pickGroupPlaces fills the create dialog's choice of place.
func (e *UserGroupEditModal) pickGroupPlaces(c *core.App) {
	e.places = c.GroupPlaces()
	if len(e.places) > 0 {
		e.home = e.places[0]
	}
	e.rights, e.rightsKnown = core.UsergroupRights{Create: len(e.places) > 0}, true
}

// SetPlace picks the i-th place. Those picked for another don't go along: they may
// not be in this one.
func (e *UserGroupEditModal) SetPlace(i int) {
	if i < 0 || i >= len(e.places) || e.places[i] == e.home {
		return
	}
	e.home = e.places[i]
	e.members.SetPicked(nil)
	e.nameErr = ""
	e.nameAt, e.nameQ = e.placeAt, e.name.Text()
	e.nameGen++
}

// placeField is the choice of place, under its label; only its name where there is one.
func (e *UserGroupEditModal) placeField(gtx layout.Context, th *theme.Theme, cl *Colors, y, w int) layout.Dimensions {
	if e.placeClk.Clicked(gtx) && len(e.places) > 1 {
		labels, sel := make([]string, len(e.places)), 0
		for i, p := range e.places {
			labels[i] = p.Name
			if p == e.home {
				sel = i
			}
		}
		e.h.ShowOverlay(NewOptionList(e.h, e.placeBox.Add(e.m.rect.Min), labels, sel, e.SetPlace))
	}
	e.placeAt = gtx.Now
	return at(gtx, image.Pt(0, y), func(gtx layout.Context) layout.Dimensions {
		lh, h := dp(gtx, 22), dp(gtx, 36)
		at(gtx, image.Point{}, func(gtx layout.Context) layout.Dimensions {
			return vcenter(gtx, lh, func(gtx layout.Context) layout.Dimensions {
				return text(gtx, th, 15, theme.Bold, cl.Fg, i18n.L("Team"))
			})
		})
		yy := lh + dp(gtx, 8)
		if len(e.places) < 2 {
			d := at(gtx, image.Pt(0, yy), func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints = layout.Constraints{Max: image.Pt(w, 1<<20)}
				return para(gtx, th, 15, 22, theme.Regular, cl.Fg, e.home.Name, 0)
			})
			return layout.Dimensions{Size: image.Pt(w, yy+d.Size.Y+dp(gtx, 20))}
		}
		at(gtx, image.Pt(0, yy), func(gtx layout.Context) layout.Dimensions {
			return esSelectBox(gtx, th, cl, &e.placeClk, e.home.Name, false, w, h, e.m.ringOn(gtx, &e.placeClk))
		})
		yy += h + dp(gtx, 4)
		d := at(gtx, image.Pt(0, yy), func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Constraints{Max: image.Pt(w, 1<<20)}
			return para(gtx, th, 13, 18, theme.Regular, cl.Fg3, i18n.L("Only people of this team can be in the group."), 0)
		})
		return layout.Dimensions{Size: image.Pt(w, yy+d.Size.Y+dp(gtx, 20))}
	})
}

// groupRefused is why a change of a group didn't happen, for a toast or an alert.
func groupRefused(c *core.App, err error, home core.GroupPlace) string {
	if err == nil {
		return ""
	}
	if c != nil {
		if s := c.GroupRefusal(err, home); s != "" {
			return s
		}
	}
	return nsUG.T("We’re not sure why, but that didn’t work. Try again?")
}

// shownGroupID is group id as it is known where the group is.
func shownGroupID(c *core.App, id string) string {
	if c != nil {
		if there := c.GroupHome(id).ID; there != "" {
			return there
		}
	}
	return id
}
