package teams

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/some-du6e/clack/internal/demo"
)

// Changing groups. A tag belongs to a team, whose people are the only ones it
// may have, and who may change it is up to the organization and to the team.

// The codes a refusal about groups is told to the app with.
const (
	RefusedGroupName   = "name_already_exists"
	RefusedGroupEnded  = "name_of_ended_group" // the name is one's that was deactivated
	RefusedGroups      = "too_many_groups"     // in the team
	RefusedTheirGroups = "too_many_groups_for_someone"
	refusedNoGroup     = "no_such_subteam"

	oldTag = "TagVersionIsOld" // somebody changed it since
)

// tagSaid is what the service of tags says when it refuses, which is a
// sentence and not a code, and the name it has here.
var tagSaid = []struct{ part, code string }{
	{"targeting feature is disabled", "TagsAreOff"},
	{"only team owners can manage tags", "TagsAreOwners"},
	{"guests do not have permission", "TagsAreNotGuests"},
	{"source is not allowed", "TagsAreNotFromHere"},
	{"tag already exists", "TagNameIsTaken"},
	{"does not match the current version", oldTag},
	{"has been deleted but not purged", "TagNameIsOfDeleted"},
	{"cannot modify a deleted tag", "TagIsDeleted"},
	{"tags for team", "TooManyTags"},
	{"tags for member", "TooManyTagsForMember"},
	{"cannot hold more than", "TagIsFull"},
	{"not valid members of the team", "NotOfTheTeam"},
	{"not a direct member", "NotOfTheTeam"},
	{"tag not found", "TagIsGone"},
}

func init() {
	for code, told := range map[string]string{
		"TagsAreOff": refusedRights, "TagsAreOwners": refusedRights, "TagsAreNotGuests": refusedRights, "TagsAreNotFromHere": refusedRights,
		"TagNameIsTaken": RefusedGroupName, "TagNameIsOfDeleted": RefusedGroupEnded, "TagIsDeleted": refusedNoGroup, "TagIsGone": refusedNoGroup,
		"TooManyTags": RefusedGroups, "TooManyTagsForMember": RefusedTheirGroups, "TagIsFull": RefusedFull, "NotOfTheTeam": RefusedNotInTeam,
	} {
		teamsCodes[code] = told
	}
}

// saidOfTags is the code for an answer that is one of those sentences. Nothing
// else of it is kept: it may have names.
func saidOfTags(body json.RawMessage) string {
	var text string
	if json.Unmarshal(body, &text) != nil {
		var in struct{ Message string }
		if json.Unmarshal(body, &in) != nil {
			return ""
		}
		text = in.Message
	}
	text = strings.ToLower(text)
	for _, s := range tagSaid {
		if text != "" && strings.Contains(text, s.part) {
			return s.code
		}
	}
	return ""
}

var tagPath = regexp.MustCompile(`^/api/csa/[a-z0-9-]+/api/v1/teams/([^/]+)/(tags|memberTags|tags/[A-Za-z0-9_%=-]+(/restore)?)$`)

// allowedTags is the rule for changing a team's tags.
func allowedTags(method string, u *url.URL) bool {
	m := tagPath.FindStringSubmatch(u.EscapedPath())
	if m == nil {
		return false
	}
	if team, err := url.PathUnescape(m[1]); err != nil || !threadConv.MatchString(team) {
		return false
	}
	if m[2] == "memberTags" {
		return method == http.MethodPost && (u.RawQuery == "tagType=team&action=add" || u.RawQuery == "tagType=team&action=delete")
	}
	if u.RawQuery != "" {
		return false
	}
	if m[2] == "tags" || m[3] != "" {
		return method == http.MethodPost
	}
	return method == http.MethodPatch || method == http.MethodDelete
}

// tagging is what the bridge keeps to change groups.
type tagging struct {
	turn sync.Mutex // a change at a time
	tell sync.Mutex // and a telling of the workspace at a time

	mu      sync.Mutex // the rest
	org     *orgTags
	orgAt   time.Time
	teams   map[string]teamTags
	ended   map[string][]Tag // by team, those that were deactivated
	endedAt time.Time
	changes map[string]int // by team, the changes made here
	readAt  map[string]time.Time
	byID    map[string][2]string // a group's id -> its team and tag
}

// orgTags is the organization's rule.
type orgTags struct {
	Who   string `json:"tagPermissions"`
	Teams bool   `json:"ownersCanOverwriteTagSettings"`
}

// teamTags is a team's.
type teamTags struct {
	Owners bool `json:"onlyOwnersCanUpdate"`
	at     time.Time
}

const rulesFor = 6 * time.Hour

// mayTag reports whether the viewer may change a team's tags. Until the rules
// are read nobody may.
func mayTag(owner bool, org *orgTags, team teamTags) bool {
	switch {
	case org == nil || org.Who == "disabled":
		return false
	case owner:
		return true
	case org.Teams:
		return !team.at.IsZero() && !team.Owners
	}
	return org.Who == "teamOwnersAndMembers"
}

// readTagRules reads who may change groups, when what is known is old.
func (b *Bridge) readTagRules(ctx context.Context) {
	if b.remote == nil || !b.remote.write || b.remote.only != "" {
		return
	}
	g := &b.tagging
	g.mu.Lock()
	org, old := g.org, time.Since(g.orgAt) > rulesFor
	g.mu.Unlock()
	base := b.remote.csa + "/api/v1/teams/"
	if org == nil || old {
		var got orgTags
		if err := b.remote.do(ctx, "regras dos grupos", "GET", audCSA, base+"users/me/tenantTagSettings", nil, &got); err != nil {
			log.Printf("teams: %v", err)
			return
		}
		org = &got
		g.mu.Lock()
		g.org, g.orgAt = org, time.Now()
		g.mu.Unlock()
	}
	if !org.Teams || org.Who == "disabled" {
		return
	}
	b.umu.RLock()
	teams := slices.Clone(b.tenant.Teams)
	b.umu.RUnlock()
	for _, t := range teams {
		g.mu.Lock()
		known := time.Since(g.teams[t.ID].at) < rulesFor
		g.mu.Unlock()
		if t.Rights.People || known || ctx.Err() != nil {
			continue
		}
		var got teamTags
		if err := b.remote.do(ctx, "regras dos grupos do time", "GET", audCSA, base+url.PathEscape(t.ID)+"/tagSettings", nil, &got); err != nil {
			log.Printf("teams: %v", err)
			continue
		}
		got.at = time.Now()
		g.mu.Lock()
		if g.teams == nil {
			g.teams = map[string]teamTags{}
		}
		g.teams[t.ID] = got
		g.mu.Unlock()
	}
}

func (b *Bridge) mayGroup(t Team) bool {
	if b.remote == nil || !b.remote.write || b.remote.only != "" {
		return false
	}
	b.tagging.mu.Lock()
	defer b.tagging.mu.Unlock()
	return mayTag(t.Rights.People, b.tagging.org, b.tagging.teams[t.ID])
}

// GroupPlaces are the teams where the viewer may make groups, and change them.
func (b *Bridge) GroupPlaces() (out []demo.GroupPlace) {
	b.umu.RLock()
	teams := slices.Clone(b.tenant.Teams)
	b.umu.RUnlock()
	for _, t := range teams {
		if b.mayGroup(t) {
			out = append(out, demo.GroupPlace{ID: t.ID, Name: t.Name})
		}
	}
	return out
}

// GroupHome is where a group is, and the id it has there.
func (b *Bridge) GroupHome(id string) (home demo.GroupHome, ok bool) {
	b.tagging.mu.Lock()
	at, ok := b.tagging.byID[id]
	b.tagging.mu.Unlock()
	if !ok {
		return home, false
	}
	t, ok := b.teamNamed(at[0])
	if !ok {
		return home, false
	}
	return demo.GroupHome{Place: demo.GroupPlace{ID: t.ID, Name: t.Name}, ID: at[1], May: b.mayGroup(t)}, true
}

// teamNamed is a team by its id.
func (b *Bridge) teamNamed(id string) (Team, bool) {
	b.umu.RLock()
	defer b.umu.RUnlock()
	i := slices.IndexFunc(b.tenant.Teams, func(t Team) bool { return t.ID == id })
	if i < 0 {
		return Team{}, false
	}
	return b.tenant.Teams[i], true
}

// GroupPeople are those a group of a team may have; not whole when there are
// more than were read.
func (b *Bridge) GroupPeople(ctx context.Context, place string) (users []string, whole bool, err error) {
	if _, ok := b.teamNamed(place); !ok || b.remote == nil {
		return nil, false, errNotAllowed
	}
	r, err := b.roll(ctx, place)
	if err != nil {
		return nil, false, err
	}
	for mri := range r.who {
		users = append(users, b.userID(mri))
	}
	slices.Sort(users)
	return users, r.whole, nil
}

// LookAtGroup has a group's team read again when somebody looks at one and what is
// known of it isn't of now.
func (b *Bridge) LookAtGroup(id string) {
	b.tagging.mu.Lock()
	at, ok := b.tagging.byID[id]
	fresh := time.Since(b.tagging.readAt[at[0]]) < time.Minute
	b.tagging.mu.Unlock()
	if !ok || fresh || b.remote == nil {
		return
	}
	go func() {
		if b.reread(b.ctx, at[0]) == nil {
			b.tellGroups()
		}
	}()
}

// changing finds a group to change. The turn is the caller's until done.
func (b *Bridge) changing(id string) (t Team, tag Tag, done func(), err error) {
	b.tagging.turn.Lock()
	b.tagging.mu.Lock()
	at, known := b.tagging.byID[id]
	ended := slices.Clone(b.tagging.ended[at[0]])
	b.tagging.mu.Unlock()
	t, ok := b.teamNamed(at[0])
	i := -1
	if ok {
		if i = slices.IndexFunc(t.Tags, func(g Tag) bool { return g.ID == at[1] }); i >= 0 {
			tag = t.Tags[i]
		} else if i = slices.IndexFunc(ended, func(g Tag) bool { return g.ID == at[1] }); i >= 0 {
			tag = ended[i]
		}
	}
	switch {
	case !known || i < 0:
		err = &demo.Refusal{Code: refusedNoGroup, Err: errors.New("teams: grupo desconhecido")}
	case !b.mayGroup(t):
		err = &demo.Refusal{Code: refusedRights, Err: errNotAllowed}
	default:
		return t, tag, b.tagging.turn.Unlock, nil
	}
	b.tagging.turn.Unlock()
	return t, tag, nil, err
}

// reread reads one team's tags again. What was changed here meanwhile stands.
func (b *Bridge) reread(ctx context.Context, team string) error {
	before := b.tagChanges(team)
	got, err := b.remote.tags(ctx, team)
	if err != nil {
		log.Printf("teams: %v", err)
		return err
	}
	b.introduce(membersOf(got)) // one who isn't known isn't shown
	b.putTags(team, got, before)
	return nil
}

func membersOf(tags []Tag) (out []string) {
	for _, t := range tags {
		out = append(out, t.Members...)
	}
	return out
}

// checking is a time to see what became of a change: its own may be over.
func (b *Bridge) checking() (context.Context, context.CancelFunc) {
	return context.WithTimeout(b.ctx, 8*time.Second)
}

func (b *Bridge) tagChanges(team string) int {
	b.tagging.mu.Lock()
	defer b.tagging.mu.Unlock()
	return b.tagging.changes[team]
}

// putTags keeps what was read of a team's tags, unless one was changed here since
// before, when the reading began.
func (b *Bridge) putTags(team string, tags []Tag, before int) {
	g := &b.tagging
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.changes[team] != before {
		return
	}
	if g.readAt == nil {
		g.readAt = map[string]time.Time{}
	}
	g.readAt[team] = time.Now()
	g.ended[team] = slices.DeleteFunc(g.ended[team], func(t Tag) bool {
		return slices.ContainsFunc(tags, func(x Tag) bool { return x.ID == t.ID }) // it is back
	})
	b.umu.Lock()
	defer b.umu.Unlock()
	if i := slices.IndexFunc(b.tenant.Teams, func(t Team) bool { return t.ID == team }); i >= 0 {
		b.tenant.Teams[i].Tags = tags
	}
}

// retag changes what is known of a team's tags, after Teams did.
func (b *Bridge) retag(team string, change func(tags, ended []Tag) ([]Tag, []Tag)) {
	g := &b.tagging
	g.mu.Lock()
	if g.changes == nil {
		g.changes = map[string]int{}
	}
	g.changes[team]++
	b.umu.Lock()
	if i := slices.IndexFunc(b.tenant.Teams, func(t Team) bool { return t.ID == team }); i >= 0 {
		b.tenant.Teams[i].Tags, g.ended[team] = change(slices.Clone(b.tenant.Teams[i].Tags), slices.Clone(g.ended[team]))
	}
	b.umu.Unlock()
	g.mu.Unlock()
	b.tellGroups()
}

func sameTag(id string) func(Tag) bool { return func(t Tag) bool { return t.ID == id } }

// tellGroups has the workspace's groups be the teams' tags.
func (b *Bridge) tellGroups() {
	b.tagging.tell.Lock()
	defer b.tagging.tell.Unlock()
	b.sess.World.SetUsergroups(b.groups())
}

// tagDone is the end of a change Teams may have made without its answer
// arriving: the team is read again, and is says whether it is done.
func (b *Bridge) tagDone(team string, err error, is func([]Tag) bool) error {
	if err == nil || !unsure(err) {
		return err
	}
	ctx, cancel := b.checking()
	defer cancel()
	got, e := b.remote.tags(ctx, team)
	if e != nil || !is(got) {
		return err
	}
	return nil
}

func (r *Remote) tagsOf(team string) string { return r.csa + "/api/v1/teams/" + url.PathEscape(team) }

// NewGroup makes a group of users in a team.
func (b *Bridge) NewGroup(place, name, about string, users []string) (string, error) {
	t, ok := b.teamNamed(place)
	if !ok || !b.mayGroup(t) {
		return "", &demo.Refusal{Code: refusedRights, Err: errNotAllowed}
	}
	b.tagging.turn.Lock()
	defer b.tagging.turn.Unlock()
	ctx, cancel := b.writing()
	defer cancel()
	who, all := b.mris(users)
	if !all {
		return "", &demo.Refusal{Code: RefusedNotInTeam, Err: errors.New("teams: pessoa desconhecida")}
	}
	var made rawTag
	err := b.remote.do(ctx, "criar grupo", "POST", audCSA, b.remote.tagsOf(t.ID)+"/tags",
		obj{"threadId": t.ID, "tagName": name, "tagDescription": about, "memberIds": who}, &made)
	tag := made.tag()
	if err == nil && tag.ID == "" {
		err = noTag{}
	}
	if err != nil {
		if tag, err = b.madeAnyway(t, name, who, err); err != nil {
			return "", whyRefused(logged(err))
		}
	}
	if tag.Name == "" {
		tag.Name, tag.About = name, about
	}
	tag.Members, tag.partial = who, false
	tag.Mine = slices.Contains(who, b.tenant.Self)
	b.retag(t.ID, func(tags, ended []Tag) ([]Tag, []Tag) {
		return append(slices.DeleteFunc(tags, sameTag(tag.ID)), tag), ended
	})
	log.Printf("teams: grupo criado, com %d pessoas", len(who))
	return tagID(t.ID, tag.ID), nil
}

// madeAnyway is the group that was made and whose answer didn't arrive, or err. One that
// somebody else made meanwhile by that name isn't it, and is shown.
func (b *Bridge) madeAnyway(t Team, name string, who []string, err error) (Tag, error) {
	ctx, cancel := b.checking()
	defer cancel()
	before := b.tagChanges(t.ID)
	got, e := b.remote.tags(ctx, t.ID)
	if e != nil {
		return Tag{}, err
	}
	i := slices.IndexFunc(got, func(g Tag) bool {
		return strings.EqualFold(g.Name, name) && !slices.ContainsFunc(t.Tags, sameTag(g.ID)) &&
			same(slices.DeleteFunc(slices.Clone(g.Members), func(m string) bool { return m == b.tenant.Self && !slices.Contains(who, m) }), who)
	})
	if i >= 0 && (unsure(err) || errors.As(err, new(noTag))) {
		return got[i], nil
	}
	b.introduce(membersOf(got))
	b.putTags(t.ID, got, before)
	b.tellGroups()
	return Tag{}, err
}

// noTag is an answer that says a group was made, and not which.
type noTag struct{}

func (noTag) Error() string { return "teams: criar grupo: resposta sem o grupo" }

// mris are users as Teams knows them, and whether it was all of them. Some of those
// it may be are given: who is in a group may be somebody nothing else is known of.
func (b *Bridge) mris(users []string, some ...string) (out []string, all bool) {
	by := map[string]string{}
	for _, m := range some {
		by[b.userID(m)] = m
	}
	all = true
	for _, u := range users {
		mri := by[u]
		if p, ok := b.person(u); mri == "" && ok {
			mri = p.MRI
		}
		if mri == "" {
			all = false
		} else if !slices.Contains(out, mri) {
			out = append(out, mri)
		}
	}
	return out, all
}

// EditGroup changes a group's name, what it says of itself, or both. What isn't changed
// here stays as it is in Teams.
func (b *Bridge) EditGroup(id string, name, about *string) error {
	t, tag, done, err := b.changing(id)
	if err != nil {
		return err
	}
	defer done()
	ctx, cancel := b.writing()
	defer cancel()
	var now rawTag
	var asked Tag
	patch := func(was Tag) error {
		now, asked = rawTag{}, was
		if name != nil {
			asked.Name = *name
		}
		if about != nil {
			asked.About = *about
		}
		if asked.Name == was.Name && asked.About == was.About {
			now.Version = version(was.Version)
			return nil
		}
		return b.remote.ask(ctx, request{what: "editar grupo", method: "PATCH", aud: audCSA, url: b.remote.tagsOf(t.ID) + "/tags/" + url.PathEscape(tag.ID),
			headers: obj{"if-match": was.Version}, body: obj{"tagName": asked.Name, "tagDescription": asked.About}}, &now)
	}
	if tag.Version != "" {
		err = patch(tag)
	}
	if old := (teamsNo{}); tag.Version == "" || errors.As(err, &old) && old.code == oldTag { // somebody changed it since: the people, or the rest
		var is Tag
		if is, err = b.tagNow(ctx, t.ID, tag.ID); err == nil {
			err = patch(is)
		}
	}
	if err = b.tagDone(t.ID, err, func(got []Tag) bool {
		i := slices.IndexFunc(got, sameTag(tag.ID))
		return i >= 0 && got[i].Name == asked.Name && got[i].About == asked.About
	}); err != nil {
		return whyRefused(logged(err))
	}
	b.retag(t.ID, func(tags, ended []Tag) ([]Tag, []Tag) {
		if i := slices.IndexFunc(tags, sameTag(tag.ID)); i >= 0 {
			tags[i].Name, tags[i].About, tags[i].Version = asked.Name, asked.About, string(now.Version) // without one it is asked for
		}
		return tags, ended
	})
	return nil
}

// tagNow is a tag as it is in Teams, with everybody in it.
func (b *Bridge) tagNow(ctx context.Context, team, id string) (Tag, error) {
	got, err := b.remote.tags(ctx, team)
	if err != nil {
		return Tag{}, err
	}
	i := slices.IndexFunc(got, sameTag(id))
	if i < 0 {
		return Tag{}, &demo.Refusal{Code: refusedNoGroup, Err: errors.New("teams: o grupo não existe mais")}
	}
	is := got[i]
	if is.partial {
		is.Members, err = b.remote.tagMembers(ctx, b.remote.tagsOf(team), id)
	}
	return is, err
}

// SetGroupUsers has who was shown in a group be users. It is what they changed of that which
// changes: who came or went elsewhere, or wasn't shown, stays so.
func (b *Bridge) SetGroupUsers(id string, shown, users []string) error {
	t, tag, done, err := b.changing(id)
	if err != nil {
		return err
	}
	defer done()
	if len(users) == 0 {
		return &demo.Refusal{Code: "no_users_provided", Err: errors.New("teams: um grupo sem ninguém não existe")}
	}
	ctx, cancel := b.writing()
	defer cancel()
	base := b.remote.tagsOf(t.ID)
	is, err := b.tagNow(ctx, t.ID, tag.ID) // people are put in it by its name, which may be another by now
	if err != nil {
		return whyRefused(logged(err))
	}
	has := is.Members
	known := slices.Concat(has, tag.Members, []string{b.tenant.Self})
	want, all := b.mris(users, known...)
	if !all {
		return &demo.Refusal{Code: RefusedNotInTeam, Err: errors.New("teams: pessoa desconhecida")}
	}
	were, _ := b.mris(shown, known...)
	var add, del []string
	for _, m := range want {
		if !slices.Contains(were, m) && !slices.Contains(has, m) {
			add = append(add, m)
		}
	}
	for _, m := range were {
		if !slices.Contains(want, m) && slices.Contains(has, m) {
			del = append(del, m)
		}
	}
	nobody := !slices.ContainsFunc(has, func(m string) bool { return !slices.Contains(del, m) })
	if len(add) == 0 && nobody {
		add = want // Teams ends a tag nobody is in
	}
	left := slices.Concat(slices.DeleteFunc(slices.Clone(has), func(m string) bool { return slices.Contains(del, m) }), add)
	change := func(what, action string, who []string, of obj) error {
		if len(who) == 0 {
			return nil
		}
		of["memberIds"] = who
		return b.remote.do(ctx, what, "POST", audCSA, base+"/memberTags?tagType=team&action="+action, of, nil)
	}
	if err = change("pôr pessoas no grupo", "add", add, obj{"tagNames": []string{is.Name}}); err == nil && nobody {
		err = b.inTag(ctx, base, tag.ID, add) // else taking the others out would end it
	}
	if err == nil {
		err = change("tirar pessoas do grupo", "delete", del, obj{"tagIds": []string{tag.ID}})
	}
	if err != nil { // some of it may be done
		ctx, cancel := b.checking()
		defer cancel()
		got, e := b.remote.tagMembers(ctx, base, tag.ID)
		if e != nil {
			return whyRefused(logged(err))
		}
		if same(got, left) {
			err = nil
		}
		left = got
	}
	b.introduce(left)
	b.retag(t.ID, func(tags, ended []Tag) ([]Tag, []Tag) {
		if i := slices.IndexFunc(tags, sameTag(tag.ID)); i >= 0 {
			tags[i].Name, tags[i].About = is.Name, is.About
			tags[i].Members, tags[i].Mine, tags[i].partial, tags[i].Version = left, slices.Contains(left, b.tenant.Self), false, ""
		}
		return tags, ended
	})
	return whyRefused(logged(err))
}

// inTag waits a moment for who to be in a tag.
func (b *Bridge) inTag(ctx context.Context, base, tag string, who []string) error {
	for try := range 4 {
		if try > 0 {
			time.Sleep(inTagAgain)
		}
		got, err := b.remote.tagMembers(ctx, base, tag)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(who, func(m string) bool { return !slices.Contains(got, m) }) {
			return nil
		}
	}
	return errors.New("teams: quem foi posto no grupo não está nele")
}

// inTagAgain is how long until it is asked again. A var for tests.
var inTagAgain = 700 * time.Millisecond

// same reports whether a and b are the same people.
func same(a, b []string) bool {
	return len(a) == len(b) && !slices.ContainsFunc(a, func(m string) bool { return !slices.Contains(b, m) })
}

// EndGroup deactivates a group. Teams keeps it for a while.
func (b *Bridge) EndGroup(id string) error {
	t, tag, done, err := b.changing(id)
	if err != nil {
		return err
	}
	defer done()
	ctx, cancel := b.writing()
	defer cancel()
	err = b.remote.do(ctx, "desativar grupo", "DELETE", audCSA, b.remote.tagsOf(t.ID)+"/tags/"+url.PathEscape(tag.ID), nil, nil)
	if err = b.tagDone(t.ID, err, func(got []Tag) bool { return !slices.ContainsFunc(got, sameTag(tag.ID)) }); err != nil && !isStatus(err, http.StatusNotFound) {
		return whyRefused(logged(err))
	}
	tag.ended = time.Now()
	b.retag(t.ID, func(tags, ended []Tag) ([]Tag, []Tag) {
		return slices.DeleteFunc(tags, sameTag(tag.ID)), append(slices.DeleteFunc(ended, sameTag(tag.ID)), tag)
	})
	return nil
}

// ReopenGroup has a deactivated group back, with its people.
func (b *Bridge) ReopenGroup(id string) error {
	t, tag, done, err := b.changing(id)
	if err != nil {
		return err
	}
	defer done()
	ctx, cancel := b.writing()
	defer cancel()
	err = b.remote.do(ctx, "reativar grupo", "POST", audCSA, b.remote.tagsOf(t.ID)+"/tags/"+url.PathEscape(tag.ID)+"/restore", nil, nil)
	if err = b.tagDone(t.ID, err, func(got []Tag) bool { return slices.ContainsFunc(got, sameTag(tag.ID)) }); err != nil {
		return whyRefused(logged(err))
	}
	tag.ended, tag.Version = time.Time{}, ""
	b.retag(t.ID, func(tags, ended []Tag) ([]Tag, []Tag) {
		return append(slices.DeleteFunc(tags, sameTag(tag.ID)), tag), slices.DeleteFunc(ended, sameTag(tag.ID))
	})
	if b.reread(ctx, t.ID) == nil { // who is in it now
		b.tellGroups()
	}
	return nil
}

// EndedGroups reads the groups that were deactivated, where the viewer may have
// them back. Somebody is waiting: it isn't asked twice in a minute, nor for long.
func (b *Bridge) EndedGroups(ctx context.Context) {
	g := &b.tagging
	g.mu.Lock()
	fresh := time.Since(g.endedAt) < time.Minute
	g.endedAt = time.Now()
	g.mu.Unlock()
	if fresh || b.remote == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var all sync.WaitGroup
	for _, p := range b.GroupPlaces() {
		before := b.tagChanges(p.ID)
		all.Add(1)
		go func() {
			defer all.Done()
			got, err := b.remote.deletedTags(ctx, p.ID)
			if err != nil {
				log.Printf("teams: %v", err)
				return
			}
			g.mu.Lock()
			defer g.mu.Unlock()
			if g.changes[p.ID] == before {
				g.ended[p.ID] = got
			}
		}()
	}
	all.Wait()
	b.tellGroups()
}

func (r *Remote) deletedTags(ctx context.Context, team string) ([]Tag, error) {
	var raw json.RawMessage
	if err := r.do(ctx, "grupos desativados", "GET", audCSA, r.tagsOf(team)+"/deletedTags", nil, &raw); err != nil {
		return nil, err
	}
	var list []rawTag
	if json.Unmarshal(raw, &list) != nil { // it comes in either of the two
		var in struct {
			Cards []rawTag `json:"tagCards"`
			Tags  []rawTag `json:"deletedTags"`
		}
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		list = append(in.Cards, in.Tags...)
	}
	var out []Tag
	for _, c := range list {
		if t := c.tag(); t.ID != "" && t.Name != "" {
			t.ended = time.Now()
			out = append(out, t)
		}
	}
	return out, nil
}
