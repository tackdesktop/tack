package demo

import (
	"context"
	"net/url"
	"slices"
	"strings"

	"github.com/some-du6e/clack/internal/fakeslack"
)

// Groups is a Remote where the viewer can make user groups and change them. A group
// is in a part of the workspace (a team), and has people of it. An error a Refusal
// is of says why.
type Groups interface {
	// GroupPlaces are where the viewer may do it.
	GroupPlaces() []GroupPlace
	// GroupHome is where a group is.
	GroupHome(id string) (GroupHome, bool)
	NewGroup(place, name, about string, users []string) (id string, err error)
	// EditGroup changes the name, what it says of itself, or both: nil is as it is.
	EditGroup(id string, name, about *string) error
	// SetGroupUsers has who was shown in the group be users: the others in it stay.
	SetGroupUsers(id string, shown, users []string) error
	EndGroup(id string) error
	ReopenGroup(id string) error
	// EndedGroups brings in the groups that were deactivated; LookAtGroup one's people.
	EndedGroups(ctx context.Context)
	LookAtGroup(id string)
}

// GroupPlace is a part of the workspace that has groups.
type GroupPlace struct{ ID, Name string }

// GroupHome is where a group is: the place, its id there, and whether the viewer may
// change it.
type GroupHome struct {
	Place GroupPlace
	ID    string
	May   bool
}

func (w *World) groups() Groups {
	if w.custom == nil {
		return nil
	}
	g, _ := w.custom.Remote.(Groups)
	return g
}

// groupsDo are the writes Groups has a method for.
func groupsDo(method string) bool {
	switch method {
	case "usergroups.create", "usergroups.update", "usergroups.users.update", "usergroups.disable", "usergroups.enable":
		return true
	}
	return false
}

// groupAPI answers what is asked of the user groups of a Remote that has them.
func (w *World) groupAPI(method string, f url.Values) (out any, handled bool) {
	g := w.groups()
	if g == nil {
		return nil, false
	}
	id := f.Get("usergroup")
	switch method {
	case "search.team": // the directory's, which has the deactivated ones too
		if strings.Contains(f.Get("query"), `"value":"group"`) && f.Get("include_deleted") == "1" {
			g.EndedGroups(context.Background())
		}
		return nil, false
	case "usergroups.users.list":
		g.LookAtGroup(id)
		return nil, false
	case "subteams.validateName":
		if w.groupNamed(g, f.Get("target_team"), f.Get("name")) {
			return failMap("name_already_exists"), true
		}
		return okMap(), true
	case "subteams.validateHandle": // it is made of the name
		return okMap(), true
	}
	if w.custom.ReadOnly {
		return nil, false
	}
	var err error
	switch method {
	case "usergroups.create":
		name, users := strings.TrimSpace(f.Get("name")), idsIn(f.Get("users"))
		switch {
		case name == "":
			return failMap("invalid_name"), true
		case len(users) == 0:
			return failMap("no_users_provided"), true
		}
		id, err = g.NewGroup(f.Get("place"), name, strings.TrimSpace(f.Get("description")), users)
	case "usergroups.update":
		var name, about *string
		if v := strings.TrimSpace(f.Get("name")); v != "" {
			name = &v
		}
		if f.Has("description") {
			v := strings.TrimSpace(f.Get("description"))
			about = &v
		}
		err = g.EditGroup(id, name, about)
	case "usergroups.users.update":
		users := idsIn(f.Get("users"))
		if len(users) == 0 {
			return failMap("no_users_provided"), true
		}
		shown := idsIn(f.Get("shown"))
		if !f.Has("shown") {
			shown = w.seenIn(id)
		}
		err = g.SetGroupUsers(id, shown, users)
	case "usergroups.disable":
		err = g.EndGroup(id)
	case "usergroups.enable":
		err = g.ReopenGroup(id)
	default:
		return nil, false
	}
	if err != nil {
		return refusedFor(err), true
	}
	if now, ok := w.fs.UsergroupAnswer(id); ok {
		return okMap("usergroup", now), true
	}
	return failMap("no_such_subteam"), true
}

func idsIn(list string) (out []string) {
	for _, id := range strings.Split(list, ",") {
		if id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// groupNamed reports whether a group of place has that name already.
func (w *World) groupNamed(g Groups, place, name string) bool {
	w.mu.Lock()
	groups := slices.Clone(w.ws.Usergroups)
	w.mu.Unlock()
	return slices.ContainsFunc(groups, func(x fakeslack.UsergroupFixture) bool {
		home, _ := g.GroupHome(x.Group.ID)
		return home.Place.ID == place && x.Group.DateDelete == 0 && strings.EqualFold(x.Group.Name, strings.TrimSpace(name))
	})
}

// seenIn are the people of a group for who doesn't say whom they saw: all but those whose
// accounts are closed, who are in no list, and whom nobody asked to go.
func (w *World) seenIn(id string) (out []string) {
	w.mu.Lock()
	for _, g := range w.ws.Usergroups {
		if g.Group.ID == id {
			out = slices.Clone(g.Members)
		}
	}
	w.mu.Unlock()
	return slices.DeleteFunc(out, func(m string) bool {
		u, ok := w.fs.User(m)
		return ok && u.Deleted
	})
}
