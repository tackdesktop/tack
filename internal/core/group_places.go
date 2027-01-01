package core

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"

	"github.com/some-du6e/clack/internal/acrank"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/slack"
)

// User groups of a service whose groups are each in a part of the workspace, and have
// its people only (Tack's: a team's tags in Teams). Such a group has no handle of its
// own, no default channels and no section.

// GroupPlace is a part of the workspace that has groups.
type GroupPlace struct{ ID, Name string }

// GroupHome is where a group is: the place, its id there, and whether the viewer may
// change it.
type GroupHome struct {
	Place GroupPlace
	ID    string
	May   bool
}

// Groups is what such a service answers of them.
type Groups struct {
	// Places are where the viewer may make groups. Views ask it every frame, and Home too.
	Places func() []GroupPlace
	Home   func(id string) (GroupHome, bool)
	// People are who a group of place may have; not whole when there are others.
	People func(ctx context.Context, place string) (users []string, whole bool, err error)
}

// GroupsInPlaces reports whether the workspace's groups are of that kind.
func (a *App) GroupsInPlaces() bool { return a != nil && a.NotSlack }

// GroupPlaces are where the viewer may make a group.
func (a *App) GroupPlaces() []GroupPlace {
	if a.GroupsIn.Places == nil {
		return nil
	}
	return a.GroupsIn.Places()
}

// GroupHome is where group id is; zero where it isn't known.
func (a *App) GroupHome(id string) (h GroupHome) {
	if a.GroupsIn.Home != nil {
		h, _ = a.GroupsIn.Home(id)
	}
	return h
}

// GroupRights is UsergroupRights of one group, where each has its own.
func (a *App) GroupRights(id string) UsergroupRights {
	may, some := a.GroupHome(id).May, len(a.GroupPlaces()) > 0
	return UsergroupRights{Edit: may, Create: may, Delete: may, EditAny: may, DeleteAny: may, CreateAny: some}
}

// MaxGroupName is how long a group's name may be.
func (a *App) MaxGroupName() int {
	if a.GroupsInPlaces() {
		return 40
	}
	return 80
}

// PlaceCandidates is UsergroupMemberCandidates for a group of place: only its people,
// guests too, those the viewer talks to first.
func (a *App) PlaceCandidates(ctx context.Context, query, place string) ([]User, error) {
	if a.GroupsIn.People == nil {
		return nil, errors.New("core: nobody knows who is there")
	}
	ids, whole, err := a.GroupsIn.People(ctx, place)
	if err != nil {
		return nil, err
	}
	in := setOf(ids)
	words := strings.Fields(acrank.Fold(query))
	seen := map[string]bool{}
	var us []User
	take := func(u User) {
		if seen[u.ID] || u.ID == "USLACKBOT" || u.IsBot || u.Deleted || whole && !in[u.ID] {
			return
		}
		seen[u.ID] = true
		us = append(us, u)
	}
	for _, id := range ids {
		su, ok := a.S.User(id)
		if !ok {
			continue
		}
		u := a.userOf(su)
		name := acrank.Fold(u.Name + " " + u.RealName + " " + u.Email)
		if !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(name, w) }) {
			take(u)
		}
	}
	slices.SortStableFunc(us, func(x, y User) int { return strings.Compare(acrank.Fold(x.Name), acrank.Fold(y.Name)) })
	if len(words) > 0 && (!whole || len(us) < len(ids)) { // somebody of it may not be known here yet
		found, err := a.SearchUsers(ctx, query, 40)
		if err != nil {
			log.Printf("user groups: %v", err)
		}
		for _, u := range found {
			take(u)
		}
	}
	us = frecencySortBy(a.FrecencyCache(), query, us, func(u User) string { return u.ID })
	return us[:min(len(us), 40)], nil
}

// GroupRefusal says why a service other than Slack didn't make or change a group of
// place; "" where the dialogs' own words do.
func (a *App) GroupRefusal(err error, place GroupPlace) string {
	var se *slack.Error
	if !a.GroupsInPlaces() || !errors.As(err, &se) {
		return ""
	}
	switch se.Code {
	case "name_already_exists":
		return i18n.T("user_groups", "This name is already in use by another group.")
	case "name_of_ended_group":
		return i18n.L("A group with this name was deactivated. Enable it, or choose another name.")
	case "too_many_groups":
		return i18n.F("{team} can’t have more groups.", "team", place.Name)
	case "too_many_groups_for_someone":
		return i18n.F("One of these people can’t be in more groups of {team}.", "team", place.Name)
	case "too_many_people":
		return i18n.L("No more people fit in this group.")
	case "not_in_team":
		return i18n.F("Somebody here isn’t in {team} anymore. Only people of the team can be in its groups.", "team", place.Name)
	case "no_such_subteam":
		return i18n.L("This group doesn’t exist anymore.")
	case "restricted_action":
		return i18n.F("You can’t change the groups of {team}.", "team", place.Name)
	case "ratelimited":
		return i18n.L("Too many changes at once. Try again in a minute.")
	}
	return ""
}
