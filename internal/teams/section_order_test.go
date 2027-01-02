package teams

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

func sectionNames(call func(string, ...string) map[string]any) (out []string) {
	list, _ := call("users.channelSections.list")["channel_sections"].([]any)
	for _, x := range list {
		m := x.(map[string]any)
		name, _ := m["name"].(string)
		if name == "" {
			name = m["type"].(string)
		}
		out = append(out, name)
	}
	return out
}

func TestWeave(t *testing.T) {
	own := func(id string) bool { return strings.HasPrefix(id, "f") }
	for _, c := range []struct{ name, saved, now, want string }{
		{"as it was", "t1 f1 d f2", "f1 f2 d t1", "t1 f1 d f2"},
		{"Teams has them the other way round", "t1 f1 d f2", "f2 f1 d t1", "t1 f2 d f1"},
		{"one made since", "t1 f1 d", "f1 f3 d t1", "t1 f1 f3 d"},
		{"one made since, first of all", "t1 d", "f3 d t1", "f3 t1 d"},
		{"one that isn't shown keeps its place", "t1 m d", "d t1", "t1 m d"},
		{"a folder that is gone", "t1 f1 f2 d", "f2 d t1", "t1 f1 f2 d"},
		{"one made after the favorites there, which are elsewhere here", "s d f1", "f1 s f3 d", "s d f1 f3"},
		{"two made, over the viewer's own", "s d f1", "s f3 f4 f1 d", "s d f3 f4 f1"},
		{"a folder over one that is gone", "f9 f1 d f2", "f2 f1 d", "f9 f2 d f1"},
	} {
		if got := strings.Join(weave(strings.Fields(c.saved), strings.Fields(c.now), own), " "); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

// A section dropped somewhere else stays there: the folders' order is Teams'
// too, and what Teams has no order for is kept here.
func TestSectionsArePlaced(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	s := &folderServer{version: 7, folders: []rawFolder{{ID: "fav", Type: "Favorites"}, {ID: "f1", Name: "Uma", Type: "UserCreated"}, {ID: "sys", Type: "RecentChats"}, {ID: "f2", Name: "Outra", Type: "UserCreated"}},
		order: []string{"fav", "f1", "sys", "f2"}}
	p.mu.Lock()
	p.hook = s.answer
	p.mu.Unlock()
	l, err := b.remote.readFolders(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b.filed(l)
	place := func(id, next string) map[string]any {
		return call("users.channelSections.set", "channel_section_id", id, "next_channel_section_id", next)
	}
	is := func(what string, want ...string) {
		t.Helper()
		got := slices.DeleteFunc(sectionNames(call), func(s string) bool { return s == "temporary_channels" }) // it shows only with something in it
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	one, other, team := sectionID(call, "Uma"), sectionID(call, "Outra"), sectionID(call, "Time")
	is("at first", "recent_apps", "stars", "Uma", "Outra", "direct_messages", "Time", "Reuniões", "channels")

	writes := p.count("conversationFolders")
	if r := place(team, one); r["ok"] != true {
		t.Fatalf("a team's: %v", r)
	}
	is("a team over a folder", "recent_apps", "stars", "Time", "Uma", "Outra", "direct_messages", "Reuniões", "channels")
	if n := p.count("conversationFolders"); n != writes {
		t.Errorf("Teams was told of its place: %d requests", n-writes)
	}
	if r := place(other, team); r["ok"] != true {
		t.Fatalf("a folder's: %v", r)
	}
	is("a folder over them", "recent_apps", "stars", "Outra", "Time", "Uma", "direct_messages", "Reuniões", "channels")
	if got := strings.Join(s.order, " "); got != "fav f2 sys f1" {
		t.Errorf("Teams has %s", got)
	}
	if r := place(one, ""); r["ok"] != true {
		t.Fatalf("to the end: %v", r)
	}
	is("to the end", "recent_apps", "stars", "Outra", "Time", "direct_messages", "Reuniões", "channels", "Uma")

	// in Teams they are put the other way round: here they change places
	s.mu.Lock()
	s.order, s.version = []string{"fav", "f1", "sys", "f2"}, s.version+1
	s.mu.Unlock()
	l, _ = b.remote.readFolders(t.Context())
	b.filed(l)
	is("changed in Teams", "recent_apps", "stars", "Uma", "Time", "direct_messages", "Reuniões", "channels", "Outra")

	// one Teams doesn't keep goes back
	s.mu.Lock()
	s.deaf = true
	s.mu.Unlock()
	if r := place(other, one); r["ok"] == true {
		t.Error("an order Teams didn't keep was taken")
	}
	is("not kept", "recent_apps", "stars", "Uma", "Time", "direct_messages", "Reuniões", "channels", "Outra")
	if r := place("L0NOSUCH", one); r["ok"] == true {
		t.Error("a section there isn't")
	}

	// and the next start has it
	raw, err := b.sess.World.State("")
	if err != nil {
		t.Fatal(err)
	}
	b.sess.World.SetPrefs(map[string]any{sectionOrderPref: ""})
	b.sess.World.SetSections(b.sections())
	if err := b.sess.World.Restore(raw); err != nil {
		t.Fatal(err)
	}
	b.sess.World.SetSections(b.sections())
	is("after a start", "recent_apps", "stars", "Uma", "Time", "direct_messages", "Reuniões", "channels", "Outra")
}

func TestWhereAConversationBelongs(t *testing.T) {
	b, _, call := serveRemoteAs(t, true)
	dm, _ := b.idOf(chatID)
	general, _ := b.idOf(generalConv)
	team := sectionID(call, "Time")
	for _, c := range []struct {
		ch, home string
		moves    bool
	}{{dm, "", true}, {general, team, true}, {calConv, "", true}, {"D0NOSUCH", "", false}} {
		if home, moves := b.HomeSection(c.ch); home != c.home || moves != c.moves {
			t.Errorf("%s: %q %v, want %q %v", c.ch, home, moves, c.home, c.moves)
		}
	}
	for id, want := range map[string]bool{team: true, meetingsID: true, starsID: false, "L0TEAMSDMS00": false, "": false} {
		if got := b.FixedSection(id); got != want {
			t.Errorf("%q is fixed: %v", id, got)
		}
	}
}

// The general list, read every half an hour, has the folders too. However it
// says their order, or when it doesn't, what the viewer dragged stays.
func TestDraggedOrderOutlivesTheList(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	s := &folderServer{version: 7, folders: []rawFolder{{ID: "fav", Type: "Favorites"}, {ID: "f1", Name: "Uma", Type: "UserCreated"}, {ID: "sys", Type: "RecentChats"}, {ID: "f2", Name: "Outra", Type: "UserCreated"}},
		order: []string{"fav", "f1", "sys", "f2"}}
	shape := ""
	p.mu.Lock()
	p.hook = func(method, u, body string, again bool) (int, string) {
		if method != "GET" || !strings.Contains(u, "/api/v3/teams/users/me?") {
			return s.answer(method, u, body, again)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		teams := `"teams":[{"id":"19:t@thread.tacv2","displayName":"Time","channels":[{"id":"19:t@thread.tacv2","displayName":"General"}]}]`
		folders, order := jsonOf(s.folders), jsonOf(s.order)
		switch shape {
		case "inside":
			return 200, `{` + teams + `,"conversationFolders":{"folderHierarchyVersion":9,"conversationFolders":` + folders + `,"conversationFolderOrder":` + order + `}}`
		case "beside":
			return 200, `{` + teams + `,"conversationFolders":` + folders + `,"conversationFolderOrder":` + order + `}`
		case "odd":
			return 200, `{` + teams + `,"conversationFolders":` + folders + `,"conversationFolderOrder":{"fav":1}}`
		}
		return 200, `{` + teams + `,"conversationFolders":` + folders + `}`
	}
	p.mu.Unlock()
	l, err := b.remote.readFolders(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b.filed(l)
	if r := call("users.channelSections.set", "channel_section_id", slackID("L", "f2"), "next_channel_section_id", slackID("L", "f1")); r["ok"] != true {
		t.Fatal(r)
	}
	for _, shape = range []string{"inside", "beside", "odd", "nowhere"} {
		asked := p.count("/api/v3/teams/users/me?")
		b.refreshChannels(t.Context())
		if p.count("/api/v3/teams/users/me?") == asked {
			t.Fatal("the list wasn't read")
		}
		if got := only(sectionNames(call), func(n string) bool { return n == "Uma" || n == "Outra" }); !slices.Equal(got, []string{"Outra", "Uma"}) {
			t.Errorf("the order is %s: %v", shape, got)
		}
	}
}

// The calendar and Claude, which Teams has never heard of, are favorites and go
// into the viewer's sections as everybody else.
func TestTacksOwnConversationsAreFiled(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	s := &folderServer{version: 7, folders: []rawFolder{{ID: "fav", Type: "Favorites"}, {ID: "f1", Name: "Uma", Type: "UserCreated"}}, order: []string{"fav", "f1"}}
	p.mu.Lock()
	p.hook = s.answer
	p.mu.Unlock()
	l, err := b.remote.readFolders(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b.filed(l)
	where := func() map[string]string {
		out := map[string]string{}
		for _, x := range b.sections() {
			for _, ch := range x.Channels {
				if onlyHere(ch) {
					if out[ch] != "" {
						t.Errorf("%s is in %s and %s", ch, out[ch], x.Type)
					}
					out[ch] = x.Type
				}
			}
		}
		return out
	}
	if at := where(); at[calConv] != "recent_apps" {
		t.Fatalf("to begin with: %v", at)
	}
	writes := s.version
	if m := call("stars.add", "channel", calConv); m["ok"] != true || where()[calConv] != "stars" {
		t.Fatalf("starred: %v %v", m, where())
	}
	uma := slackID("L", "f1")
	move := func(ch, in, out string) map[string]any {
		enc := func(sec string) string {
			if sec == "" {
				return "[]"
			}
			return `[{"channel_section_id":"` + sec + `","channel_ids":["` + ch + `"]}]`
		}
		return call("users.channelSections.channels.bulkUpdate", "insert", enc(in), "remove", enc(out))
	}
	if m := move(calConv, uma, ""); m["ok"] != true || where()[calConv] != "standard" {
		t.Fatalf("filed: %v %v", m, where())
	}
	if m := move(calConv, meetingsID, ""); m["ok"] == true {
		t.Error("put among the meetings")
	}
	if m := call("stars.remove", "channel", calConv); m["ok"] != true || where()[calConv] != "standard" {
		t.Errorf("no longer a favorite, which it wasn't: %v %v", m, where())
	}
	if m := move(calConv, "", uma); m["ok"] != true || where()[calConv] != "recent_apps" {
		t.Errorf("taken out: %v %v", m, where())
	}
	if s.version != writes {
		t.Error("Teams was told of it")
	}
	if m := call("conversations.mark", "channel", calConv, "ts", "1700000000.000100", "tack_unread", "1"); m["ok"] != true {
		t.Errorf("left unread: %v", m)
	}
	move(calConv, uma, "") // and the section goes
	if m := call("users.channelSections.delete", "channel_section_id", uma); m["ok"] != true || where()[calConv] != "recent_apps" {
		t.Errorf("its section was deleted: %v %v", m, where())
	}
}

// What the viewer files in Teams is here when Teams says that something
// changed, or a while later when it doesn't.
func TestSectionsChangedElsewhere(t *testing.T) {
	soon, rest, again := elsewhereSoon, elsewhereRest, elsewhereAgain
	elsewhereSoon, elsewhereRest = 20*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { elsewhereSoon, elsewhereRest, elsewhereAgain = soon, rest, again })
	b, p, _ := serveRemoteAs(t, true)
	s := &folderServer{version: 7, folders: []rawFolder{{ID: "fav", Type: "Favorites"}, {ID: "f1", Name: "Uma", Type: "UserCreated"}}, order: []string{"fav", "f1"}}
	p.mu.Lock()
	p.hook = s.answer
	p.mu.Unlock()
	dm, _ := b.idOf(chatID)
	starred := func() bool {
		for _, x := range b.sections() {
			if x.Type == "stars" {
				return slices.Contains(x.Channels, dm)
			}
		}
		return false
	}
	change := func(on bool) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.version++
		s.take(0, chatID)
		if on {
			s.put(0, chatID)
		}
	}
	change(true)
	b.pushed(`{"channel":"event","eventKind":"other","resourceType":"somethingElse"}`)
	reads := func() int { return p.count("conversationFolders") }
	was := reads()
	time.Sleep(80 * time.Millisecond)
	if reads() != was || starred() {
		t.Error("read for a notice of something else")
	}
	for range 20 {
		b.pushed(`{"channel":"event","eventKind":"other","resourceType":"tpsUpdate"}`)
	}
	eventually(t, "the favorite made in Teams never came", starred)
	if n := reads() - was; n != 1 {
		t.Errorf("%d reads for one burst", n)
	}

	change(false) // and Teams says nothing of it
	if b.sectionsAreOld() {
		t.Error("old at once")
	}
	elsewhereAgain = 0
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b.Focus(true)
	go b.Follow(ctx)
	eventually(t, "the favorite undone in Teams stayed", func() bool { return !starred() })
}
