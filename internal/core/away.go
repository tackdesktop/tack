package core

import (
	"time"

	"github.com/some-du6e/clack/internal/slack"
)

// Who can't answer now, for the bar over the message field (gGCe's display
// rules, boot-shared).

// Partner is the person of a conversation between two, false for anything
// else, and for a talk with oneself, a bot or somebody deactivated.
func (a *App) Partner(ch string) (User, bool) {
	c, ok := a.S.Conv(ch)
	if !ok || !c.IsIM || c.User == "" || c.User == a.S.SelfID() {
		return User{}, false
	}
	u, ok := a.S.RawUser(c.User)
	if !ok || u.IsBot || u.Deleted || u.ID == "USLACKBOT" || u.ID == "USLACK" {
		return User{}, false
	}
	return a.userOf(u), true
}

// AwayIn are the people of a direct message, or of a group one, who are out of
// office at now, the viewer left out.
func (a *App) AwayIn(ch string, now time.Time) []User {
	c, ok := a.S.Conv(ch)
	if !ok || !c.IsIM && !c.IsMPIM {
		return nil
	}
	ids := c.Members
	if c.IsIM {
		ids = []string{c.User}
	}
	var out []User
	for _, id := range ids {
		if id == a.S.SelfID() {
			continue
		}
		if u, ok := a.S.RawUser(id); ok && !u.Deleted && u.Profile.StatusTextCanonical == slack.OutOfOffice {
			if v := a.userOf(u); v.IsOutOfOffice(now) {
				out = append(out, v)
			}
		}
	}
	return out
}
