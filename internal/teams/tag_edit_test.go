package teams

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/store"
)

// tagsOnly is a team's tags as their service keeps them.
type tagsOnly struct {
	tags, ended map[string]*rawTag
	refuse      string // what it says instead
	lose        bool   // it does as asked, and the answer doesn't arrive
	deaf        bool   // it says yes to who comes in, and does nothing
	fail        func() // what happens instead of a group being made, with no answer
	wrote       []string
	few         int      // a card has only the first of its people, when it isn't 0
	asked       []string // the tags whose people were asked for
}

func (s *tagsOnly) card(t *rawTag) string {
	members := t.Members
	if s.few > 0 {
		members = members[:min(s.few, len(members))]
	}
	return fmt.Sprintf(`{"tagId":%q,"tagName":%q,"tagDescription":%q,"version":%q,"memberCount":%d,"currentMemberIsPartOfTag":%v,"memberIds":["%s"]}`,
		t.ID, t.Name, t.About, t.Version, len(t.Members), slices.Contains(t.Members, "8:orgid:me"), strings.Join(members, `","`))
}

func (s *tagsOnly) cards(of map[string]*rawTag) string {
	var out []string
	for _, id := range slices.Sorted(maps.Keys(of)) {
		out = append(out, s.card(of[id]))
	}
	return `[` + strings.Join(out, ",") + `]`
}

func bump(t *rawTag) { t.Version += "x" }

// answer is the service's, 0 for what isn't asked of it.
func (s *tagsOnly) answer(method, at, body, version string) (int, string) {
	u, err := url.Parse(at)
	if err != nil || !strings.Contains(u.Path, "/api/v1/teams/") {
		return 0, ""
	}
	_, path, _ := strings.Cut(u.Path, "/api/v1/teams/")
	if path == "users/me/tenantTagSettings" {
		return 200, `{"tagPermissions":"teamOwnersAndMembers","ownersCanOverwriteTagSettings":false}`
	}
	_, path, _ = strings.Cut(path, "/")
	if method != "GET" {
		s.wrote = append(s.wrote, method+" "+path+" "+u.RawQuery+" "+body)
		if s.refuse != "" {
			return 400, fmt.Sprintf("%q", s.refuse)
		}
	}
	field := func(name string) string {
		_, rest, _ := strings.Cut(body, `"`+name+`":"`)
		v, _, _ := strings.Cut(rest, `"`)
		return v
	}
	list := func(name string) []string {
		_, rest, ok := strings.Cut(body, `"`+name+`":[`)
		if !ok {
			return nil
		}
		v, _, _ := strings.Cut(rest, `]`)
		return strings.Split(strings.ReplaceAll(v, `"`, ""), ",")
	}
	done := func(answer string) (int, string) {
		if s.lose {
			s.lose = false
			return 504, "null"
		}
		return 200, answer
	}
	parts := strings.Split(path, "/")
	switch {
	case path == "tagCards":
		return 200, `{"tagCards":` + s.cards(s.tags) + `}`
	case path == "deletedTags":
		return 200, s.cards(s.ended)
	case len(parts) == 3 && parts[2] == "members":
		t := s.tags[parts[1]]
		if t == nil {
			return 404, `"Tag not found"`
		}
		s.asked = append(s.asked, parts[1])
		return 200, `{"members":[{"memberId":"` + strings.Join(t.Members, `"},{"memberId":"`) + `"}]}`
	case method == "POST" && path == "tags" && s.fail != nil:
		s.fail()
		return 503, "null"
	case s.deaf && strings.HasSuffix(u.RawQuery, "action=add"):
		return 200, "{}"
	case method == "POST" && path == "tags":
		t := &rawTag{ID: fmt.Sprint("new", len(s.tags)), Name: field("tagName"), About: field("tagDescription"), Version: "1", Members: list("memberIds")}
		s.tags[t.ID] = t
		return done(s.card(t))
	case method == "PATCH" && len(parts) == 2:
		t := s.tags[parts[1]]
		if string(t.Version) != version {
			return 412, `"Your version of the tag does not match the current version of it."`
		}
		t.Name, t.About = field("tagName"), field("tagDescription")
		bump(t)
		return done(s.card(t))
	case method == "DELETE" && len(parts) == 2:
		s.ended[parts[1]] = s.tags[parts[1]]
		delete(s.tags, parts[1])
		return done("null")
	case method == "POST" && len(parts) == 3 && parts[2] == "restore":
		s.tags[parts[1]] = s.ended[parts[1]]
		delete(s.ended, parts[1])
		return done("null")
	case method == "POST" && path == "memberTags":
		for id, t := range s.tags {
			if strings.HasSuffix(u.RawQuery, "action=add") && slices.Contains(list("tagNames"), t.Name) {
				t.Members = append(t.Members, list("memberIds")...)
				bump(t)
			}
			if strings.HasSuffix(u.RawQuery, "action=delete") && slices.Contains(list("tagIds"), id) {
				t.Members = slices.DeleteFunc(t.Members, func(m string) bool { return slices.Contains(list("memberIds"), m) })
				bump(t)
				if len(t.Members) == 0 {
					delete(s.tags, id)
				}
			}
		}
		return done("{}")
	}
	return 0, ""
}

const ana, bia = "8:orgid:ana", "8:orgid:bia"

func withGroups(t *testing.T) (*Bridge, *tagsOnly, func(string, ...string) map[string]any) {
	b, p, call := serveRemoteAs(t, true)
	s := &tagsOnly{ended: map[string]*rawTag{}, tags: map[string]*rawTag{
		"tag1": {ID: "tag1", Name: "Plantão", About: "quem atende hoje", Version: "7", Members: []string{ana, "8:orgid:me"}},
		"tag2": {ID: "tag2", Name: "deploys", Version: "3", Members: []string{ana}},
	}}
	p.mu.Lock()
	p.hook = func(method, at, body string, _ bool) (int, string) { return s.answer(method, at, body, p.version) }
	p.mu.Unlock()
	b.umu.Lock()
	b.users[slackID("U", bia)] = User{MRI: bia, Name: "Bia"}
	b.umu.Unlock()
	b.sess.World.PutUser(b.user(User{MRI: bia, Name: "Bia"}))
	b.Tags(context.Background())
	p.mu.Lock()
	s.wrote = nil
	p.mu.Unlock()
	return b, s, call
}

// Who may change groups is up to the organization, and where it lets them, to the team.
func TestWhoMayChangeGroups(t *testing.T) {
	known := teamTags{at: time.Now()}
	closed := teamTags{at: time.Now(), Owners: true}
	for _, c := range []struct {
		name  string
		owner bool
		org   *orgTags
		team  teamTags
		want  bool
	}{
		{"before anything is known", true, nil, known, false},
		{"off", true, &orgTags{Who: "disabled"}, known, false},
		{"off, whatever teams say", true, &orgTags{Who: "disabled", Teams: true}, known, false},
		{"an owner", true, &orgTags{Who: "teamOwners"}, teamTags{}, true},
		{"a member, of owners only", false, &orgTags{Who: "teamOwners"}, known, false},
		{"a member", false, &orgTags{Who: "teamOwnersAndMembers"}, teamTags{}, true},
		{"a word we don't know", false, &orgTags{Who: "somebody"}, known, false},
		{"where the team says no", false, &orgTags{Who: "teamOwnersAndMembers", Teams: true}, closed, false},
		{"where the team says yes", false, &orgTags{Who: "teamOwners", Teams: true}, known, true},
		{"where the team didn't say yet", false, &orgTags{Who: "teamOwnersAndMembers", Teams: true}, teamTags{}, false},
	} {
		if got := mayTag(c.owner, c.org, c.team); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func TestMakeAGroup(t *testing.T) {
	b, s, call := withGroups(t)
	places := b.GroupPlaces()
	if len(places) != 1 || places[0].ID != teamID {
		t.Fatalf("places %+v", places)
	}
	if r := call("subteams.validateName", "name", "PLANTÃO", "target_team", teamID); r["error"] != "name_already_exists" {
		t.Errorf("a name that is taken: %v", r)
	}
	if r := call("subteams.validateName", "name", "Plantão", "target_team", "19:other@thread.tacv2"); r["ok"] != true {
		t.Errorf("another team has that name: %v", r)
	}
	for _, lose := range []bool{false, true} {
		s.lose, s.wrote = lose, nil
		name := fmt.Sprint("Loja ", lose)
		r := call("usergroups.create", "name", " "+name+" ", "place", teamID, "description", "a loja", "users", b.userID(ana)+","+b.userID(bia))
		g, _ := r["usergroup"].(map[string]any)
		if g["name"] != name || g["description"] != "a loja" || g["user_count"] != 2.0 {
			t.Fatalf("answer lost %v: %v", lose, r)
		}
		if len(s.wrote) != 1 || !strings.Contains(s.wrote[0], `"threadId":"`+teamID+`"`) || !strings.Contains(s.wrote[0], bia) {
			t.Errorf("asked: %q", s.wrote)
		}
		if home, ok := b.GroupHome(g["id"].(string)); !ok || !home.May || home.Place.ID != teamID || !strings.HasPrefix(home.ID, "new") {
			t.Errorf("home %+v, %v", home, ok)
		}
	}
	if r := call("usergroups.create", "name", "sem ninguém", "place", teamID); r["error"] != "no_users_provided" {
		t.Errorf("with nobody: %v", r)
	}
	if r := call("usergroups.create", "name", "x", "place", "19:other@thread.tacv2", "users", b.userID(ana)); r["error"] != "restricted_action" {
		t.Errorf("where one may not: %v", r)
	}
}

func TestEditAGroup(t *testing.T) {
	b, s, call := withGroups(t)
	id := tagID(teamID, "tag1")
	if r := call("usergroups.update", "usergroup", id, "name", "Plantão 2", "description", ""); r["ok"] != true || s.tags["tag1"].Name != "Plantão 2" || s.tags["tag1"].About != "" {
		t.Fatalf("%v, %+v", r, s.tags["tag1"])
	}
	// somebody changed it meanwhile: the version is another
	bump(s.tags["tag1"])
	s.wrote = nil
	if r := call("usergroups.update", "usergroup", id, "name", "Plantão 3", "description", "x"); r["ok"] != true || s.tags["tag1"].Name != "Plantão 3" || len(s.wrote) != 2 {
		t.Errorf("%v, %+v, %q", r, s.tags["tag1"], s.wrote)
	}
	s.lose = true
	if r := call("usergroups.update", "usergroup", id, "name", "Plantão 4", "description", "x"); r["ok"] != true {
		t.Errorf("the answer was lost: %v", r)
	}
	s.wrote = nil
	if r := call("usergroups.update", "usergroup", id, "name", "Plantão 4", "description", "x"); r["ok"] != true || len(s.wrote) != 0 {
		t.Errorf("nothing changed: %v, %q", r, s.wrote)
	}
	// it keeps its id, and its people
	g, members, _ := b.Session().FS.UsergroupNow(id)
	if g.Name != "Plantão 4" || len(members) != 2 {
		t.Errorf("%+v, %v", g, members)
	}
	if r := call("usergroups.update", "usergroup", "S0NOBODY", "name", "x"); r["error"] != "no_such_subteam" {
		t.Errorf("one that isn't there: %v", r)
	}
}

func TestPeopleOfAGroup(t *testing.T) {
	b, s, call := withGroups(t)
	id := tagID(teamID, "tag1")
	me, a, bi := demo.SelfID, b.userID(ana), b.userID(bia)
	set := func(users ...string) map[string]any {
		s.wrote = nil
		return call("usergroups.users.update", "usergroup", id, "users", strings.Join(users, ","))
	}
	has := func(want ...string) {
		t.Helper()
		if t1 := s.tags["tag1"]; t1 == nil || !same(t1.Members, want) {
			t.Errorf("Teams has %+v, want %v", t1, want)
		}
		if _, got, _ := b.Session().FS.UsergroupNow(id); len(got) != len(want) {
			t.Errorf("here it has %v, want %d", got, len(want))
		}
	}
	if r := set(me, bi); r["ok"] != true || len(s.wrote) != 2 || !strings.Contains(s.wrote[0], "action=add") {
		t.Errorf("%v, %q", r, s.wrote)
	}
	has("8:orgid:me", bia)
	// Carla came by Teams itself, and nobody here saw it: she stays
	s.tags["tag1"].Members = append(s.tags["tag1"].Members, "8:orgid:carla")
	if r := set(bi, a); r["ok"] != true {
		t.Error(r)
	}
	has(bia, ana, "8:orgid:carla")
	if mine := call("usergroups.membership")["usergroups"]; mine != nil && len(mine.([]any)) != 0 {
		t.Errorf("still mine: %v", mine)
	}
	// everybody who would stay had left there: Teams ends a tag with nobody in it
	s.tags["tag1"].Members = []string{ana}
	if r := set(bi); r["ok"] != true {
		t.Error(r)
	}
	has(bia)
	s.lose = true
	if r := set(bi, a); r["ok"] != true {
		t.Errorf("the answer was lost: %v", r)
	}
	has(bia, ana)
	if r := set("UNOBODY"); r["error"] != "not_in_team" {
		t.Errorf("somebody nobody knows: %v", r)
	}
	if r := set(); r["error"] != "no_users_provided" {
		t.Errorf("nobody: %v", r)
	}
	has(bia, ana)
}

const carla = "8:orgid:carla"

// dialog is the app's for who is in a group: it shows them, and saves what was made of that.
type dialog struct {
	*testing.T
	svc   *core.App
	id    string
	shown []string
}

// opens opens it on tag1, in an app of the bridge's own.
func opens(t *testing.T, b *Bridge) *dialog {
	c, err := b.Session().NewClient()
	if err != nil {
		t.Fatal(err)
	}
	svc := core.New(c, store.New(t.TempDir()))
	svc.NotSlack = true
	t.Cleanup(svc.Shutdown)
	if err := svc.Boot(t.Context()); err != nil {
		t.Fatal(err)
	}
	svc.SetRealtime(true)
	eventually(t, "connected", func() bool { return b.Session().FS.Sockets() > 0 })
	if _, err := svc.Usergroups(t.Context(), "", 0); err != nil {
		t.Fatal(err)
	}
	d := &dialog{T: t, svc: svc, id: tagID(teamID, "tag1")}
	d.looks()
	return d
}

func (d *dialog) looks() {
	d.Helper()
	if _, _, err := d.svc.UsergroupUsers(d.Context(), d.svc.StoredUsergroup(d.id), ""); err != nil {
		d.Fatal(err)
	}
	d.shown = nil
	us, _ := d.svc.CachedUsergroupUsers(d.id, false)
	for _, u := range us {
		d.shown = append(d.shown, u.ID)
	}
}

func (d *dialog) saves(add string, del ...string) {
	d.Helper()
	users := slices.DeleteFunc(slices.Clone(d.shown), func(u string) bool { return slices.Contains(del, u) })
	if add != "" {
		users = append(users, add)
	}
	if err := d.svc.SetUsergroupUsers(d.Context(), d.svc.StoredUsergroup(d.id), users, d.shown); err != nil {
		d.Error(err)
	}
}

// Who changes a group's people sees them first. Those they didn't see, as they came
// meanwhile or as nobody here knew them, stay in it.
func TestPeopleNotShownStay(t *testing.T) {
	for name, c := range map[string]struct{ known, before, again bool }{
		"she came with the dialog open":        {known: true},
		"nobody knew her":                      {},
		"nobody knew her, and she was there":   {before: true},
		"and in the second change, one by one": {again: true},
	} {
		t.Run(name, func(t *testing.T) {
			b, s, _ := withGroups(t)
			if c.known {
				b.introduce([]string{carla})
			}
			comes := func() {
				s.tags["tag1"].Members = append(s.tags["tag1"].Members, carla)
				bump(s.tags["tag1"])
				if err := b.reread(t.Context(), teamID); err != nil {
					t.Fatal(err)
				}
				b.tellGroups()
			}
			if c.before {
				comes()
			}
			d := opens(t, b)
			if !c.before {
				comes()
			}
			if c.before && len(d.shown) != 3 {
				t.Errorf("the dialog shows %v: she is missing", d.shown)
			}
			d.saves(b.userID(bia))
			want := []string{ana, "8:orgid:me", carla, bia}
			if c.again {
				d.saves("", b.userID(ana)) // the same dialog, open all the time
				want = want[1:]
			}
			if got := s.tags["tag1"].Members; !same(got, want) {
				t.Errorf("Teams has %v, want %v", got, want)
			}
			if d.looks(); len(d.shown) != len(want) {
				t.Errorf("the next one shows %v, want %d", d.shown, len(want))
			}
		})
	}
}

// People are put in a group by its name: the one it has now, not the one it had.
func TestPeopleOfARenamedGroup(t *testing.T) {
	b, s, call := withGroups(t)
	s.tags["tag1"].Name = "Plantão antigo"
	s.tags["tag3"] = &rawTag{ID: "tag3", Name: "Plantão", Version: "1", Members: []string{ana}}
	id := tagID(teamID, "tag1")
	if r := call("usergroups.users.update", "usergroup", id, "users", strings.Join([]string{b.userID(ana), demo.SelfID, b.userID(bia)}, ",")); r["ok"] != true {
		t.Error(r)
	}
	if !slices.Contains(s.tags["tag1"].Members, bia) || slices.Contains(s.tags["tag3"].Members, bia) {
		t.Errorf("it has %v, and another %v", s.tags["tag1"].Members, s.tags["tag3"].Members)
	}
	if g, _, _ := b.Session().FS.UsergroupNow(id); g.Name != "Plantão antigo" {
		t.Errorf("here it is %q", g.Name)
	}
	// all of its people are others now
	s.tags["tag2"].Name = "deploys-sp"
	if r := call("usergroups.users.update", "usergroup", tagID(teamID, "tag2"), "users", b.userID(bia)); r["ok"] != true || s.tags["tag2"] == nil || !same(s.tags["tag2"].Members, []string{bia}) {
		t.Errorf("%v, %+v", r, s.tags["tag2"])
	}
	// nobody is taken out of it if those who take their place didn't come in
	was := inTagAgain
	inTagAgain = time.Millisecond
	t.Cleanup(func() { inTagAgain = was })
	s.deaf = true
	if r := call("usergroups.users.update", "usergroup", tagID(teamID, "tag2"), "users", b.userID(ana)); r["ok"] == true || s.tags["tag2"] == nil || !same(s.tags["tag2"].Members, []string{bia}) {
		t.Errorf("%v, %+v", r, s.tags["tag2"])
	}
	// and one that isn't there is told
	delete(s.tags, "tag1")
	if r := call("usergroups.users.update", "usergroup", id, "users", b.userID(bia)); r["error"] != "no_such_subteam" {
		t.Errorf("it is gone: %v", r)
	}
}

// What is changed here is only that: somebody may have changed the rest meanwhile.
func TestEditOnlyWhatChanged(t *testing.T) {
	for name, c := range map[string]struct {
		asked       []string
		name, about string
	}{
		"the purpose": {[]string{"description", "outro"}, "Plantão SP", "outro"},
		"the name":    {[]string{"name", "Plantão RJ"}, "Plantão RJ", "só SP"},
		"neither":     {nil, "Plantão SP", "só SP"},
	} {
		b, s, call := withGroups(t)
		id := tagID(teamID, "tag1")
		s.tags["tag1"].Name, s.tags["tag1"].About = "Plantão SP", "só SP"
		bump(s.tags["tag1"])
		if r := call("usergroups.update", append([]string{"usergroup", id}, c.asked...)...); r["ok"] != true {
			t.Errorf("%s: %v", name, r)
		}
		if got := s.tags["tag1"]; got.Name != c.name || got.About != c.about {
			t.Errorf("%s: %+v", name, got)
		}
		if g, _, _ := b.Session().FS.UsergroupNow(id); c.asked != nil && (g.Name != c.name || g.Description != c.about) {
			t.Errorf("%s: here %+v", name, g)
		}
	}
}

// A name may have none of our letters.
func TestNameOfOtherLetters(t *testing.T) {
	b, s, call := withGroups(t)
	r := call("usergroups.create", "name", "🔥", "place", teamID, "users", b.userID(ana))
	if g, _ := r["usergroup"].(map[string]any); g["name"] != "🔥" || g["handle"] != "🔥" {
		t.Errorf("%v", r)
	}
	r = call("usergroups.update", "usergroup", tagID(teamID, "tag1"), "name", "営業 東京")
	if g, _ := r["usergroup"].(map[string]any); g["handle"] != "営業-東京" || s.tags["tag1"].Name != "営業 東京" {
		t.Errorf("%v", r)
	}
	if list, _ := call("usergroups.list")["usergroups"].([]any); len(list) != 3 {
		t.Errorf("%d groups", len(list))
	}
}

// Making a group gets no answer: it is that one only if it is new and of those people.
func TestMadeAnyway(t *testing.T) {
	for name, c := range map[string]struct {
		theirs []string // who is in the one that is there
		old    bool     // it was there before
		ok     bool
	}{
		"ours":                         {[]string{ana}, false, true},
		"somebody else's":              {[]string{"8:orgid:carla"}, false, false},
		"somebody else's, with us all": {[]string{ana, bia}, false, false},
		"one from before":              {[]string{ana}, true, false},
	} {
		b, s, _ := withGroups(t)
		theirs := &rawTag{ID: "tag7", Name: "Loja", Version: "1", Members: c.theirs}
		if c.old {
			s.tags["tag7"] = theirs
			b.Tags(t.Context())
		}
		s.fail = func() { s.tags["tag7"] = theirs }
		id, err := b.NewGroup(teamID, "Loja", "", []string{b.userID(ana)})
		if (err == nil) != c.ok || c.ok && id != tagID(teamID, "tag7") {
			t.Errorf("%s: %q, %v", name, id, err)
		}
		if _, ok := b.GroupHome(tagID(teamID, "tag7")); !ok {
			t.Errorf("%s: it isn't shown", name)
		}
	}
}

// The time to make it is over, and there is still some to see what became of it.
func TestMadeTooLate(t *testing.T) {
	b, _, _ := withGroups(t)
	who := []string{ana}
	s := b.remote
	if err := s.do(t.Context(), "criar grupo", "POST", audCSA, s.tagsOf(teamID)+"/tags", obj{"threadId": teamID, "tagName": "Loja", "tagDescription": "", "memberIds": who}, nil); err != nil {
		t.Fatal(err)
	}
	tm, _ := b.teamNamed(teamID)
	if tag, err := b.madeAnyway(tm, "Loja", who, context.DeadlineExceeded); err != nil || tag.ID == "" {
		t.Errorf("%+v, %v", tag, err)
	}
}

func TestEndAGroup(t *testing.T) {
	b, s, call := withGroups(t)
	id := tagID(teamID, "tag1")
	if r := call("usergroups.disable", "usergroup", id); r["ok"] != true || s.tags["tag1"] != nil {
		t.Fatal(r)
	}
	live := func() (n int) { list, _ := call("usergroups.list")["usergroups"].([]any); return len(list) }
	if live() != 1 {
		t.Errorf("%d groups", live())
	}
	if _, ok := b.tagIn(b.byConv[teamID], id); ok {
		t.Error("it can still be called")
	}
	search := func() (ended []string) {
		r := call("search.team", "query", `{"type":"and","clauses":[{"type":"is","value":"group"}]}`, "include_deleted", "1")
		for _, g := range r["items"].([]any) {
			if g := g.(map[string]any); g["date_delete"] != 0.0 {
				ended = append(ended, g["name"].(string))
			}
		}
		return ended
	}
	// and one that was ended elsewhere, before
	s.ended["tag9"] = &rawTag{ID: "tag9", Name: "Antigo", Members: []string{bia}}
	if got := search(); !slices.Equal(got, []string{"Plantão", "Antigo"}) && !slices.Equal(got, []string{"Antigo", "Plantão"}) {
		t.Errorf("the deactivated: %v", got)
	}
	b.Tags(context.Background()) // the next round keeps them
	if got := search(); len(got) != 2 {
		t.Errorf("after a round: %v", got)
	}
	if r := call("usergroups.enable", "usergroup", id); r["ok"] != true || s.tags["tag1"] == nil || live() != 2 {
		t.Errorf("%v, %d groups", r, live())
	}
	if got := search(); !slices.Equal(got, []string{"Antigo"}) {
		t.Errorf("after it is back: %v", got)
	}
	s.ended["tag1"] = &rawTag{ID: "tag1", Name: "Plantão", Members: []string{ana}} // the list of them is late
	b.tagging.endedAt = time.Time{}
	if got := search(); !slices.Equal(got, []string{"Antigo"}) {
		t.Errorf("it is back, and deactivated too: %v", got)
	}
	n := 0
	for _, g := range b.groups() {
		if g.Group.ID == id {
			n++
		}
	}
	if n != 1 {
		t.Errorf("it is back, and there %d times", n)
	}
	delete(s.ended, "tag1")
	s.lose = true
	if r := call("usergroups.disable", "usergroup", id); r["ok"] != true {
		t.Errorf("the answer was lost: %v", r)
	}
}

// What Teams says of why is told to the app by a name; nothing else of it is kept.
func TestGroupsRefused(t *testing.T) {
	b, s, call := withGroups(t)
	id := tagID(teamID, "tag1")
	for said, want := range map[string]string{
		"Only team owners can manage tags":                                        "restricted_action",
		"The tag already exists":                                                  RefusedGroupName,
		"The tag has been deleted but not purged":                                 RefusedGroupEnded,
		"You have exceeded the max number of: '200' tags for team":                RefusedGroups,
		"You have exceeded the max number of: '25' tags for member Fulana":        RefusedTheirGroups,
		"The tag cannot hold more than: '200' members":                            RefusedFull,
		"one or more members are not valid members of the team: 8:orgid:somebody": RefusedNotInTeam,
		"who knows": "service_error",
	} {
		s.refuse = said
		if r := call("usergroups.create", "name", "x", "place", teamID, "users", b.userID(ana)); r["error"] != want {
			t.Errorf("%q: %v", said, r)
		}
		if r := call("usergroups.update", "usergroup", id, "name", "x"); r["error"] != want {
			t.Errorf("%q: %v", said, r)
		}
	}
	if g, _, _ := b.Session().FS.UsergroupNow(id); g.Name != "Plantão" {
		t.Errorf("it changed all the same: %+v", g)
	}
}

// A reading that began before a change doesn't undo it.
func TestReadingDoesNotUndo(t *testing.T) {
	b, _, _ := withGroups(t)
	before := b.tagChanges(teamID)
	old := slices.Clone(b.tenant.Teams[0].Tags)
	name := "Outro nome"
	if err := b.EditGroup(tagID(teamID, "tag1"), &name, nil); err != nil {
		t.Fatal(err)
	}
	b.putTags(teamID, old, before)
	if g, _ := b.teamNamed(teamID); g.Tags[0].Name != "Outro nome" {
		t.Errorf("%+v", g.Tags)
	}
}

func TestTagWritesAllowed(t *testing.T) {
	const base = "https://teams.cloud.microsoft/api/csa/amer/api/v1/teams/19%3At%40thread.tacv2"
	r := &Remote{}
	for at, want := range map[string]bool{
		"POST " + base + "/tags": true, "PATCH " + base + "/tags/MjM%3D": true, "DELETE " + base + "/tags/MjM%3D": true, "POST " + base + "/tags/MjM%3D/restore": true,
		"POST " + base + "/memberTags?tagType=team&action=add": true, "POST " + base + "/memberTags?tagType=team&action=delete": true,
		"DELETE " + base: false, "DELETE " + base + "/tags": false, "POST " + base + "/memberTags": false, "PUT " + base + "/tags/MjM%3D": false,
		"POST " + base + "/tags/MjM%3D/purge": false, "POST " + base + "/tags?x=1": false, "POST https://teams.cloud.microsoft/api/csa/amer/api/v1/teams/me/tags": false,
	} {
		method, u, _ := strings.Cut(at, " ")
		if got := r.allowedWrite(method, u); got != want {
			t.Errorf("%s: %v", at, got)
		}
	}
	r.only = "19:x@thread.v2"
	if r.allowedWrite("POST", base+"/tags") {
		t.Error("allowed with one conversation only")
	}
}

// In a team with many groups only the one that changes is read whole.
func TestPeopleOfOneOfMany(t *testing.T) {
	b, s, call := withGroups(t)
	for i := range 40 {
		id := fmt.Sprintf("many%d", i)
		s.tags[id] = &rawTag{ID: id, Name: id, Version: "v", Members: []string{"8:orgid:me", ana, bia}}
	}
	s.few, s.asked = 1, nil
	id := tagID(teamID, "tag1")
	people := strings.Join([]string{demo.SelfID, b.userID(ana), b.userID(bia)}, ",")
	if r := call("usergroups.users.update", "usergroup", id, "shown", people, "users", people); r["ok"] != true {
		t.Fatal(r)
	}
	if r := call("usergroups.users.update", "usergroup", id, "shown", people, "users", b.userID(bia)); r["ok"] != true {
		t.Fatal(r)
	}
	if got := s.tags["tag1"].Members; !same(got, []string{bia}) {
		t.Errorf("it has %q", got)
	}
	for _, one := range s.asked {
		if one != "tag1" {
			t.Fatalf("the people of %q were asked for", s.asked)
		}
	}
	s.lose = true
	if r := call("usergroups.update", "usergroup", id, "name", "Outro nome"); r["ok"] != true || s.tags["tag1"].Name != "Outro nome" {
		t.Errorf("%v, and it is %+v", r, s.tags["tag1"])
	}
	if slices.ContainsFunc(s.asked, func(one string) bool { return one != "tag1" }) {
		t.Errorf("after an answer that was lost the people of %q were asked for", s.asked)
	}
}
