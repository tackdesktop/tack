package huddleui

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/popups"
)

// invitePeople opens "Invite people to your huddle" (popups/huddle_invite.go) on
// ph, the window the ⋯ menu is in.
func (c *Controller) invitePeople(s *huddle.Session, ph popups.Host) {
	app := c.h.Core()
	if app == nil || ph == nil {
		return
	}
	ch := s.State().Channel
	cv, _ := app.Conv(ch)
	o := popups.HuddleInvite{Private: cv.Kind != "channel", Suggest: suggestFor(app, cv, ph.Invalidate), Send: s.Invite,
		Whose: func(err error) string {
			var who huddle.NotInvited
			_ = errors.As(err, &who)
			return who.User
		},
		State: func() (in []string, invited map[string]string) {
			st := s.State()
			invited = map[string]string{}
			for _, p := range st.Participants {
				if !p.Self {
					in = append(in, p.UserID)
				}
			}
			for _, v := range st.Invites {
				if v.Status != "declined" { // they may be asked again
					invited[v.UserID] = v.Status
				}
			}
			return in, invited
		}}
	if app.NotSlack {
		o.Private = false
		if cv.Kind == "im" {
			o.Note = i18n.L("A group conversation starts in Teams, with everyone in the huddle.")
		}
	} else {
		o.Link = func() { c.CopyLink(ch) }
	}
	ph.ShowOverlay(popups.NewHuddleInviteModal(ph, o))
}

// suggestFor is who HuddleInviteSuggestionTabs offers: the conversation's people,
// 25 of them, then the five the viewer talks to most lately.
func suggestFor(app *core.App, cv core.Conv, redraw func()) func() []core.User {
	const most, close = 25, 5
	var ids []string
	add := func(id string) {
		if id != "" && id != app.Self().ID && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	add(cv.User)
	for _, id := range cv.Members {
		add(id)
	}
	snap := app.SnapshotNow()
	ims := slices.DeleteFunc(slices.Clone(snap.Convs), func(x core.Conv) bool { return x.Kind != "im" || snap.Counts[x.ID].Latest == "" })
	slices.SortStableFunc(ims, func(x, y core.Conv) int {
		return strings.Compare(snap.Counts[y.ID].Latest, snap.Counts[x.ID].Latest)
	})
	var often []string
	for _, x := range ims {
		if u, ok := app.User(x.User); ok && !u.IsBot && u.ID != app.Self().ID && len(often) < close {
			often = append(often, x.User)
		}
	}
	list := func(first []core.User) *[]core.User {
		out := first
		for _, id := range append(slices.Clone(ids), often...) {
			if u, ok := app.User(id); ok && !slices.ContainsFunc(out, func(x core.User) bool { return x.ID == id }) {
				out = append(out, u)
			}
		}
		return &out
	}
	var now atomic.Pointer[[]core.User]
	now.Store(list(nil))
	if cv.Kind == "channel" || cv.Kind == "private" { // its people aren't at hand
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			us, _, err := app.Members(ctx, cv.ID, "", true)
			if err != nil {
				log.Printf("huddle: who to suggest: %v", err)
				return
			}
			us = slices.DeleteFunc(us, func(u core.User) bool { return u.ID == app.Self().ID || u.IsBot })
			now.Store(list(slices.Clip(us[:min(most, len(us))])))
			redraw()
		}()
	}
	return func() []core.User { return *now.Load() }
}
