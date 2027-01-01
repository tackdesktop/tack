package core

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/slack"
)

// ChannelTeam is the part of the workspace ch is in, "" where it has none.
func (a *App) ChannelTeam(ch string) string {
	if a.TeamOf == nil {
		return ""
	}
	team, _, _ := a.TeamOf(ch)
	return team
}

// RefusedPeople are those an answer says were left out, of several asked for;
// nil when it says nothing of each.
func RefusedPeople(err error) []string {
	var se *slack.Error
	if !errors.As(err, &se) {
		return nil
	}
	var body struct {
		Errors []struct {
			User string `json:"user"`
		} `json:"errors"`
	}
	_ = json.Unmarshal(se.Body, &body)
	var out []string
	for _, e := range body.Errors {
		if e.User != "" {
			out = append(out, e.User)
		}
	}
	return out
}

// PeopleRefusal says why a service other than Slack didn't change who is in
// ch, or who manages it, for those asked; "" where it isn't known, and the
// dialogs' own words do.
func (a *App) PeopleRefusal(err error, ch string, asked ...string) string {
	var se *slack.Error
	if !a.NotSlack || !errors.As(err, &se) {
		return ""
	}
	if left := RefusedPeople(err); len(left) > 0 {
		asked = left
	}
	switch se.Code {
	case "not_in_team":
		team := a.ChannelTeam(ch)
		if team == "" {
			return ""
		}
		if len(asked) == 1 {
			return i18n.F("{name} isn’t in {team}. Only people of the team can be in this channel.", "name", a.inviteName(asked[0]), "team", team)
		}
		return i18n.F("{count} of these people aren’t in {team}. Only people of the team can be in this channel.", "count", len(asked), "team", team)
	case "last_manager":
		return i18n.L("A channel can’t be without a Channel Manager. Make someone else one first.")
	case "last_person":
		return i18n.L("Nobody else is in this channel. It can only be deleted.")
	case "guest_forbidden":
		return i18n.L("Guests and people from other companies can’t be in this channel.")
	case "too_many_people":
		return i18n.L("This channel is full: no more people fit in it.")
	case "too_many_owners":
		return i18n.L("This channel can’t have more Channel Managers.")
	case "restricted_action":
		if whole, _ := a.InviteTeam(ch); whole != "" || a.ChannelTeam(ch) == "" {
			return "" // a team's open channel, or a group: others decide there
		}
		return i18n.L("Only a Channel Manager can change who is in this channel.")
	case "ratelimited":
		return i18n.L("Too many changes at once. Try again in a minute.")
	}
	return ""
}

// ForgetGrants has what the viewer may do in ch asked for again: it changed.
func (a *App) ForgetGrants(ch string) {
	pc := a.chPerms()
	pc.mu.Lock()
	e, known := pc.m[ch]
	if known { // what it said stands until the answer
		e.at = time.Time{}
		pc.m[ch] = e
	}
	pc.mu.Unlock()
	if known {
		a.emit(Event{Type: "permissions", Channel: ch})
	}
}

// WhyNotJoin is a CantJoin code beside the person's name, in the list of who
// can be added to ch (getChannelInviteExceptionReason's).
func (a *App) WhyNotJoin(code, ch string) string {
	switch code {
	case "already_in_channel":
		return i18n.T("channel_invite", "Already in this channel")
	case "not_in_team":
		if team := a.ChannelTeam(ch); team != "" {
			return i18n.F("Not in {team}", "team", team)
		}
	}
	return ""
}
