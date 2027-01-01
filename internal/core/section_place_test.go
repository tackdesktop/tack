package core

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/slack"
)

// answering is a hook for one method.
func answering(method string, f func(url.Values) (any, bool)) func(string, url.Values) (any, bool) {
	return func(m string, v url.Values) (any, bool) {
		if m != method {
			return nil, false
		}
		return f(v)
	}
}

func sectionIDs(a *App) (out []string) {
	a.S.RLock()
	defer a.S.RUnlock()
	for _, s := range orderSections(a.S.Sections) {
		out = append(out, s.ID)
	}
	return out
}

func TestPlaced(t *testing.T) {
	secs := func(ids string) (out []slack.Section) {
		l := strings.Fields(ids)
		for i, id := range l {
			s := slack.Section{ID: id}
			if i+1 < len(l) {
				s.Next = l[i+1]
			}
			out = append(out, s)
		}
		slices.Reverse(out) // the list comes in any order: next says where each is
		return out
	}
	for _, c := range []struct {
		id, by string
		after  bool
		want   string
	}{
		{"a", "c", false, "b a c d"}, {"a", "c", true, "b c a d"}, {"d", "a", false, "d a b c"}, {"a", "d", true, "b c d a"},
		{"b", "c", false, ""}, {"b", "a", true, ""}, {"b", "b", true, ""},
	} {
		l, err := placed(secs("a b c d"), c.id, c.by, c.after)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, s := range l {
			got = append(got, s.ID)
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s by %s (after %v): %q, want %q", c.id, c.by, c.after, got, c.want)
		}
		if len(l) > 0 && !slices.EqualFunc(orderSections(l), l, func(x, y slack.Section) bool { return x.ID == y.ID }) {
			t.Errorf("%s by %s: what each has next says otherwise", c.id, c.by)
		}
	}
	if _, err := placed(secs("a b"), "a", "x", false); err == nil {
		t.Error("by a section there isn't")
	}
}

// A section goes where it was dropped at once, its place is told in Slack's
// request, and one that is refused goes back.
func TestPlaceSection(t *testing.T) {
	fs, a := bootFake(t)
	ctx := context.Background()
	was := sectionIDs(a)
	if len(was) < 4 {
		t.Fatalf("sections %v", was)
	}
	var asked url.Values
	var during []string
	refuse := false
	fs.SetHook(answering("users.channelSections.set", func(f url.Values) (any, bool) {
		asked, during = f, sectionIDs(a)
		if refuse {
			return map[string]any{"ok": false, "error": "restricted_action"}, true
		}
		return nil, false
	}))
	id := was[0]
	want := []string{was[1], was[2], id}
	want = append(want, was[3:]...)
	if err := a.PlaceSection(ctx, id, was[2], true); err != nil {
		t.Fatal(err)
	}
	if asked.Get("channel_section_id") != id || asked.Get("next_channel_section_id") != was[3] || asked.Has("name") {
		t.Errorf("asked %v", asked)
	}
	if !slices.Equal(during, want) {
		t.Errorf("while Slack was asked: %v, want %v", during, want)
	}
	if got := sectionIDs(a); !slices.Equal(got, want) {
		t.Errorf("then: %v, want %v", got, want)
	}
	var there []string
	for _, s := range fs.Sections() {
		there = append(there, s.ID)
	}
	if !slices.Equal(there, want) {
		t.Errorf("Slack has %v, want %v", there, want)
	}

	asked = nil
	if err := a.PlaceSection(ctx, id, was[2], true); err != nil || asked != nil {
		t.Errorf("where it is already: %v, asked %v", err, asked)
	}
	refuse = true
	if err := a.PlaceSection(ctx, id, was[1], false); err == nil {
		t.Error("a refused place was taken")
	}
	if got := sectionIDs(a); !slices.Equal(got, want) || slices.Equal(during, want) {
		t.Errorf("refused: %v (during it %v), want %v", got, during, want)
	}
}

// A conversation dropped in a section is there while the service is asked, and
// back where it was when it refuses.
func TestMoveShowsAtOnce(t *testing.T) {
	fs, a := bootFake(t)
	ctx := slack.NoBackoff(context.Background())
	has := func(sec, ch string) bool {
		s, _ := a.rawSection(sec)
		return slices.Contains(s.ChannelIDsPage.ChannelIDs, ch)
	}
	s, _ := a.rawSection("L0FAKE01")
	ch := s.ChannelIDsPage.ChannelIDs[0]
	here := false
	refuse := true
	fs.SetHook(answering("users.channelSections.channels.bulkUpdate", func(_ url.Values) (any, bool) {
		here = has("L0FAKE03", ch) && !has("L0FAKE01", ch)
		if refuse {
			return map[string]any{"ok": false, "error": "restricted_action"}, true
		}
		return nil, false
	}))
	move := func() error {
		_, err := a.MoveMany(ctx, []SectionItems{{"L0FAKE03", []string{ch}}}, []SectionItems{{"L0FAKE01", []string{ch}}})
		return err
	}
	if err := move(); err == nil || !here {
		t.Errorf("refused: %v, shown meanwhile: %v", err, here)
	}
	if !has("L0FAKE01", ch) || has("L0FAKE03", ch) {
		t.Error("a refused move stayed")
	}
	refuse = false
	if err := move(); err != nil || !has("L0FAKE03", ch) || has("L0FAKE01", ch) {
		t.Errorf("moved: %v", err)
	}

	// a star that is refused goes out again, one that was kept stays
	stars := ""
	for _, s := range fs.Sections() {
		if s.Type == "stars" {
			stars = s.ID
		}
	}
	if stars == "" {
		t.Fatal("no Starred")
	}
	starred := func(id string) bool { c, _ := a.Conv(id); return c.Starred }
	a.S.RLock()
	var two []string
	for id, c := range a.S.Convs {
		if c.IsChannel && !a.starred[id] && len(two) < 2 {
			two = append(two, id)
		}
	}
	a.S.RUnlock()
	both := false
	fs.SetHook(answering("stars.add", func(f url.Values) (any, bool) {
		both = starred(two[0]) && starred(two[1])
		if f.Get("channel") == two[1] {
			return map[string]any{"ok": false, "error": "restricted_action"}, true
		}
		return nil, false
	}))
	if _, err := a.MoveMany(ctx, []SectionItems{{stars, two}}, nil); err == nil || !both {
		t.Errorf("stars: %v, both shown meanwhile: %v", err, both)
	}
	if !starred(two[0]) || starred(two[1]) {
		t.Errorf("starred: %v %v, want only the first", starred(two[0]), starred(two[1]))
	}
}

func TestSectionTakes(t *testing.T) {
	a, _ := testApp(t)
	a.S.PutConv(slack.Conversation{ID: "G1", IsMPIM: true, IsGroup: true, IsPrivate: true, Members: []string{"U1", "U2"}})
	a.S.PutConv(slack.Conversation{ID: "DB", IsIM: true, User: "UB"})
	types := []string{"standard", "stars", "channels", "direct_messages", "recent_apps", "apps", "slack_connect", "priority"}
	for ch, want := range map[string]string{
		"C1": "standard stars channels", "D1": "standard stars direct_messages", "G1": "standard stars direct_messages",
		"DB": "standard stars recent_apps apps", "C0NOSUCH": "",
	} {
		var got []string
		for _, typ := range types {
			if a.SectionTakes("L"+typ, typ, ch) {
				got = append(got, typ)
			}
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s: %q, want %q", ch, got, want)
		}
	}

	// where a section may stand for a team
	a.FixedSection = func(id string) bool { return strings.HasPrefix(id, "LTEAM") }
	a.HomeSection = func(ch string) (string, bool) {
		if ch == "C1" {
			return "LTEAM1", true
		}
		return "", ch != "DB"
	}
	for _, c := range []struct {
		id, typ, ch string
		want        bool
	}{
		{"LTEAM1", "standard", "C1", true}, {"LTEAM2", "standard", "C1", false}, {"LTEAM1", "standard", "D1", false},
		{"Lmine", "standard", "C1", true}, {"Lchannels", "channels", "C1", false}, {"Ldms", "direct_messages", "D1", true},
		{"Lmine", "standard", "DB", false}, {"Lapps", "recent_apps", "DB", false},
	} {
		if got := a.SectionTakes(c.id, c.typ, c.ch); got != c.want {
			t.Errorf("%s in %s: %v", c.ch, c.id, got)
		}
	}
}

// Two moves, one after the other, are both refused, and a third one that
// another device made meanwhile is not: the sidebar is what Slack has.
func TestRefusedMovesLeaveTheRest(t *testing.T) {
	fs, a := bootFake(t)
	a.SetRealtime(true)
	ctx := slack.NoBackoff(context.Background())
	s, _ := a.rawSection("L0FAKE01")
	ids := s.ChannelIDsPage.ChannelIDs
	one, two, three := ids[0], ids[1], ids[2]
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal(what)
			}
		}
	}
	until("no socket", func() bool { return fs.Sockets() > 0 })
	in := func(sec, ch string) bool {
		s, _ := a.rawSection(sec)
		return slices.Contains(s.ChannelIDsPage.ChannelIDs, ch)
	}
	gate := map[string]chan struct{}{one: make(chan struct{}), two: make(chan struct{})}
	out := make(chan string, 2)
	fs.SetHook(answering("users.channelSections.channels.bulkUpdate", func(f url.Values) (any, bool) {
		for ch, g := range gate {
			if strings.Contains(f.Get("insert"), ch) {
				out <- ch
				<-g
				return map[string]any{"ok": false, "error": "restricted_action"}, true
			}
		}
		return nil, false
	}))
	done := make(chan error, 2)
	for _, ch := range []string{one, two} {
		go func() {
			_, err := a.MoveMany(ctx, []SectionItems{{"L0FAKE03", []string{ch}}}, []SectionItems{{"L0FAKE01", []string{ch}}})
			done <- err
		}()
		<-out
	}
	if !in("L0FAKE03", one) || !in("L0FAKE03", two) {
		t.Error("the moves don't show while they are on their way")
	}
	phone := slack.New(a.C.Creds)
	if err := phone.Call(ctx, "users.channelSections.channels.bulkUpdate", url.Values{"insert": {`[{"channel_section_id":"L0FAKE03","channel_ids":["` + three + `"]}]`}, "remove": {`[{"channel_section_id":"L0FAKE01","channel_ids":["` + three + `"]}]`}}, nil); err != nil {
		t.Fatal(err)
	}
	fs.Push(map[string]any{"type": "channel_sections_channels_upserted"})
	time.Sleep(100 * time.Millisecond)
	if !in("L0FAKE03", one) || !in("L0FAKE03", two) {
		t.Error("a list read meanwhile took the moves back")
	}
	for _, ch := range []string{one, two} {
		close(gate[ch])
		if err := <-done; err == nil {
			t.Error("not refused")
		}
		if in("L0FAKE03", ch) || !in("L0FAKE01", ch) || in("L0FAKE03", two) != (ch == one) || in("L0FAKE03", one) {
			t.Errorf("%s isn't back where it was", ch)
		}
	}
	until("the phone's move never came", func() bool { return in("L0FAKE03", three) && !in("L0FAKE01", three) })
	if in("L0FAKE03", one) || in("L0FAKE03", two) || !in("L0FAKE01", one) || !in("L0FAKE01", two) {
		t.Error("a refused one is somewhere else")
	}
}

func TestPutBack(t *testing.T) {
	list := func(ids ...string) (out []slack.Section) {
		for i, id := range ids {
			s := slack.Section{ID: id}
			if i+1 < len(ids) {
				s.Next = ids[i+1]
			}
			out = append(out, s)
		}
		return out
	}
	for _, c := range []struct{ now, was, id, want string }{
		{"b c a", "a b c", "a", "a b c"},
		{"c a b", "a b c", "c", "a b c"},
		{"b n c a", "a b c", "a", "a b n c"}, // n came meanwhile
		{"b c a", "a b c", "gone", ""},
	} {
		var got []string
		for _, s := range putBack(list(strings.Fields(c.now)...), list(strings.Fields(c.was)...), c.id) {
			got = append(got, s.ID)
		}
		if g := strings.Join(got, " "); g != c.want {
			t.Errorf("%s back from %q: %q, want %q", c.id, c.now, g, c.want)
		}
	}
}

// A section made, renamed or deleted while a move is on its way is so at once,
// also for what comes next: the list that says it is only read after the move.
func TestSectionsChangedDuringAMove(t *testing.T) {
	fs, a := bootFake(t)
	ctx := slack.NoBackoff(context.Background())
	s, _ := a.rawSection("L0FAKE01")
	one, two := s.ChannelIDsPage.ChannelIDs[0], s.ChannelIDsPage.ChannelIDs[1]
	out, gate := make(chan struct{}), make(chan struct{})
	fs.SetHook(answering("users.channelSections.channels.bulkUpdate", func(f url.Values) (any, bool) {
		if strings.Contains(f.Get("insert"), one) {
			close(out)
			<-gate
		}
		return nil, false
	}))
	done := make(chan error, 1)
	go func() {
		_, err := a.MoveMany(ctx, []SectionItems{{"L0FAKE03", []string{one}}}, []SectionItems{{"L0FAKE01", []string{one}}})
		done <- err
	}()
	<-out
	before := func(id string) string {
		a.S.RLock()
		defer a.S.RUnlock()
		at := ""
		for _, s := range orderSections(a.S.Sections) {
			if s.ID == id {
				return at
			}
			at = s.ID
		}
		return "nowhere"
	}
	over := before("L0FAKE03")
	id, err := a.CreateSection(ctx, "New", "", "L0FAKE03")
	if err != nil {
		t.Fatal(err)
	}
	if got := before("L0FAKE03"); got != id || before(id) != over {
		t.Errorf("the new one goes after %s, and the section it was put over goes after %s", before(id), got)
	}
	if err := a.SetSectionPref(ctx, id, "sort", "alpha"); err != nil {
		t.Error(err)
	}
	if err := a.MoveToSection(ctx, id, []string{two}, nil); err != nil {
		t.Fatalf("into the new one: %v", err)
	}
	if err := a.RenameSection(ctx, id, "Newer", ""); err != nil {
		t.Fatal(err)
	}
	if s, _ := a.rawSection(id); s.Name != "Newer" || !slices.Contains(s.ChannelIDsPage.ChannelIDs, two) {
		t.Errorf("renamed, with one in it: %+v", s)
	}
	gone, err := a.DeleteSection(ctx, id)
	if _, still := a.rawSection(id); err != nil || still || before("L0FAKE03") != over {
		t.Errorf("deleted (%v), it is still there: %v; the next goes after %s", err, still, before("L0FAKE03"))
	}
	back, err := a.UndoDeleteSection(ctx, gone)
	if s, _ := a.rawSection(back); err != nil || !slices.Contains(s.ChannelIDsPage.ChannelIDs, two) {
		t.Errorf("brought back (%v): %+v", err, s)
	}
	select {
	case <-done:
		t.Fatal("the move didn't last long enough")
	default:
	}
	close(gate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	s, _ = a.rawSection(back)
	to, _ := a.rawSection("L0FAKE03")
	if !slices.Contains(s.ChannelIDsPage.ChannelIDs, two) || !slices.Contains(to.ChannelIDsPage.ChannelIDs, one) || before("L0FAKE03") != back {
		t.Errorf("after the move: %+v, %+v", s, to)
	}
}
