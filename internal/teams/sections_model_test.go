package teams

import (
	"context"
	"fmt"
	"maps"
	"math/rand"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/store"
)

// The viewer files, stars, makes, renames, deletes and orders in any order, here
// and in Teams, with Teams refusing now and then. After each of them the
// sidebar is what Teams has.

type sidebarModel struct {
	t     *testing.T
	b     *Bridge
	p     *fakePage
	s     *folderServer
	svc   *core.App
	r     *rand.Rand
	chats []string // the conversations, here
	done  []string
	no    int                // the write that Teams refuses next: 1 is the first (p.mu)
	known map[[2]string]bool // of what Teams has no order for: whether one comes before another
}

// learn takes the order the sections Teams has none for are in now. Of one that
// is empty, and so not shown, nobody knows where it is to what was moved.
func (m *sidebarModel) learn(ids []string, moved string) {
	maps.DeleteFunc(m.known, func(k [2]string, _ bool) bool { return moved != "" && (k[0] == moved || k[1] == moved) })
	rest := only(ids, func(id string) bool { return !m.b.ownFolders()(id) })
	for i, x := range rest {
		for _, y := range rest[i+1:] {
			if _, ok := m.known[[2]string{x, y}]; !ok {
				m.known[[2]string{x, y}], m.known[[2]string{y, x}] = true, false
			}
		}
	}
}

// shown is the sidebar as the app has it: each section, and its conversations.
func (m *sidebarModel) shown() (ids []string, in map[string][]string) {
	in = map[string][]string{}
	m.svc.S.RLock()
	secs := slices.Clone(m.svc.S.Sections)
	m.svc.S.RUnlock()
	next, first := map[string]slack.Section{}, map[string]bool{}
	for _, s := range secs {
		next[s.ID], first[s.ID] = s, true
	}
	for _, s := range secs {
		delete(first, s.Next)
	}
	for id := range first {
		for s, ok := next[id]; ok && !slices.Contains(ids, s.ID); s, ok = next[s.Next] {
			ids = append(ids, s.ID)
			in[s.ID] = s.ChannelIDsPage.ChannelIDs
		}
	}
	in[starsID] = nil // the window asks which are starred, not what the section lists
	for _, id := range m.chats {
		if m.svc.Starred(id) {
			in[starsID] = append(in[starsID], id)
		}
	}
	return ids, in
}

func (m *sidebarModel) wrong() string {
	ids, in := m.shown()
	own, here := m.b.ownFolders(), m.b.filedHere()
	var told []string
	for _, s := range m.b.sections() {
		told = append(told, s.ID)
	}
	if !slices.Equal(ids, told) { // told of it, or about to be
		return fmt.Sprintf("the window has %v, and the bridge %v", ids, told)
	}
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	var want []string
	at := map[string]string{}
	l := folderList{Folders: slices.Clone(m.s.folders)}
	slices.SortStableFunc(l.Folders, func(x, y rawFolder) int { return slices.Index(m.s.order, x.ID) - slices.Index(m.s.order, y.ID) })
	for _, f := range l.Folders {
		id := starsID
		if f.Type == "UserCreated" {
			id = slackID("L", f.ID)
			want = append(want, id)
		} else if f.Type != "Favorites" {
			continue
		}
		for _, it := range f.Items {
			if ch, ok := m.b.idOf(it.Conversation); ok && at[ch] == "" {
				at[ch] = id
			}
		}
	}
	if got := only(ids, own); !slices.Equal(got, want) {
		return fmt.Sprintf("the viewer's sections are %v, in Teams %v", got, want)
	}
	for i, x := range ids {
		for _, y := range ids[i+1:] {
			if before, ok := m.known[[2]string{x, y}]; ok && !before {
				return fmt.Sprintf("%s is before %s", x, y)
			}
		}
	}
	for _, ch := range m.chats {
		home, _ := m.b.HomeSection(ch)
		where := at[ch]
		if sec := here[ch]; slices.Contains(ids, sec) { // Teams has never heard of this one
			where = sec
		}
		if where == "" {
			where = home
		}
		var got []string
		for id, l := range in {
			if slices.Contains(l, ch) {
				got = append(got, id)
			}
		}
		if where == "" && len(got) == 0 || len(got) == 1 && got[0] == where {
			continue
		}
		return fmt.Sprintf("%s is in %v, in Teams in %q", ch, got, where)
	}
	return ""
}

func (m *sidebarModel) pick(ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	return ids[m.r.Intn(len(ids))]
}

// teams runs f on what Teams has, as another device would change it.
func (m *sidebarModel) teams(f func()) {
	m.s.mu.Lock()
	f()
	m.s.version++
	m.s.mu.Unlock()
}

func (m *sidebarModel) refuse(nth int) {
	m.p.mu.Lock()
	m.no = nth
	m.p.mu.Unlock()
}

// step is one thing that happens, by name.
func (m *sidebarModel) step() string {
	ctx := slack.NoBackoff(context.Background())
	ids, _ := m.shown()
	own := only(ids, m.b.ownFolders())
	ch, sec := m.pick(m.chats), m.pick(own)
	refused := m.r.Intn(8) == 0
	if refused {
		m.s.mu.Lock()
		m.s.deaf = true
		m.s.mu.Unlock()
		defer func() {
			m.s.mu.Lock()
			m.s.deaf = false
			m.s.mu.Unlock()
		}()
	} else if m.r.Intn(6) == 0 {
		m.s.mu.Lock()
		m.s.conflict = true
		m.s.mu.Unlock()
	}
	say := func(what string, err error) string {
		return fmt.Sprintf("%s (refused %v): %v", what, refused, err)
	}
	switch k := m.r.Intn(12); {
	case k < 4: // what the menus and a drop do
		to := m.pick(append([]string{starsID}, own...))
		chs := slices.Clone(m.chats)
		m.r.Shuffle(len(chs), func(i, j int) { chs[i], chs[j] = chs[j], chs[i] })
		chs = chs[:1+m.r.Intn(len(chs))]
		ch = strings.Join(chs, "+")
		var rem []core.SectionItems
		_, in := m.shown()
		for id, l := range in {
			if of := only(chs, func(ch string) bool { return slices.Contains(l, ch) }); len(of) > 0 && !m.b.FixedSection(id) {
				rem = append(rem, core.SectionItems{Section: id, Channels: of})
			}
		}
		if m.r.Intn(3) == 0 {
			m.refuse(1 + m.r.Intn(4))
			defer m.refuse(0)
		}
		mv, err := m.svc.MoveMany(ctx, []core.SectionItems{{Section: to, Channels: chs}}, rem)
		if err == nil && m.r.Intn(3) == 0 {
			err = m.svc.UndoSectionMove(ctx, mv)
			return say("move "+ch+" to "+to+" and back", err)
		}
		return say("move "+ch+" to "+to, err)
	case k == 4:
		_, in := m.shown()
		for id, l := range in {
			if slices.Contains(l, ch) && !m.b.FixedSection(id) {
				_, err := m.svc.MoveMany(ctx, nil, []core.SectionItems{{Section: id, Channels: []string{ch}}})
				return say("take "+ch+" out of "+id, err)
			}
		}
	case k == 5 && len(own) < 5:
		next := ""
		if m.r.Intn(2) == 0 {
			next = m.pick(ids)
		}
		id, err := m.svc.CreateSection(ctx, "S"+strconv.Itoa(m.r.Intn(1000)), "", next)
		if now, _ := m.shown(); err == nil && next != "" && slices.Index(now, next)-slices.Index(now, id) != 1 {
			m.t.Errorf("%s was made over %s: %v", id, next, now)
		}
		return say("make a section over "+next, err)
	case k == 6 && sec != "":
		return say("rename "+sec, m.svc.RenameSection(ctx, sec, "N"+strconv.Itoa(m.r.Intn(1000)), ""))
	case k == 7 && sec != "" && len(own) > 1:
		_, err := m.svc.DeleteSection(ctx, sec)
		return say("delete "+sec, err)
	case k < 10:
		id, by, after := m.pick(ids), m.pick(ids), m.r.Intn(2) == 0
		err := m.svc.PlaceSection(ctx, id, by, after)
		if err == nil && id != by {
			now, _ := m.shown()
			if i, j := slices.Index(now, id), slices.Index(now, by); i-j != 1 && after || j-i != 1 && !after {
				m.t.Errorf("%s isn't by %s (after it %v): %v, was %v\nTeams %v\n%s", id, by, after, now, ids, m.s.order, strings.Join(m.done, "\n"))
			}
			if !m.b.ownFolders()(id) {
				m.learn(now, id)
			}
		}
		return say(fmt.Sprintf("place %s by %s, after it %v", id, by, after), err)
	default: // in Teams
		m.teams(func() {
			made := folderList{Folders: m.s.folders}.made()
			conv, _ := m.b.convOf(m.pick(only(m.chats, func(id string) bool { return !onlyHere(id) })))
			switch m.r.Intn(4) {
			case 0:
				m.r.Shuffle(len(m.s.order), func(i, j int) { m.s.order[i], m.s.order[j] = m.s.order[j], m.s.order[i] })
			case 1:
				for i := range m.s.folders {
					m.s.take(i, conv)
				}
				if i := m.r.Intn(len(m.s.folders)); m.s.folders[i].Type != "RecentChats" {
					m.s.put(i, conv)
				}
			case 2:
				id := "t" + strconv.Itoa(m.s.version)
				m.s.folders, m.s.order = append(m.s.folders, rawFolder{ID: id, Name: "T" + id, Type: "UserCreated"}), append(m.s.order, id)
			case 3:
				if len(made) > 1 {
					id := m.pick(made)
					m.s.folders = slices.DeleteFunc(m.s.folders, func(f rawFolder) bool { return f.ID == id })
					m.s.order = slices.DeleteFunc(m.s.order, func(x string) bool { return x == id })
				}
			}
		})
		l, err := m.b.remote.readFolders(ctx)
		if err == nil {
			m.b.fileMu.Lock()
			m.b.filed(l)
			m.b.fileMu.Unlock()
		}
		return say("in Teams", err)
	}
	return ""
}

func TestSidebarIsTeams(t *testing.T) {
	rounds, from := 30, int64(1)
	if n, err := strconv.Atoi(os.Getenv("TACK_SIDEBAR_ROUNDS")); err == nil {
		rounds = n
	}
	if n, err := strconv.ParseInt(os.Getenv("TACK_SIDEBAR_FROM"), 10, 64); err == nil {
		from = n
	}
	rest := rereadRest
	rereadRest = time.Millisecond
	t.Cleanup(func() { rereadRest = rest })
	for seed := from; seed < from+int64(rounds); seed++ {
		t.Run(strconv.FormatInt(seed, 10), func(t *testing.T) { sidebarRound(t, seed) })
	}
}

func sidebarRound(t *testing.T, seed int64) {
	b, p, _ := serveRemoteAs(t, true)
	s := &folderServer{version: 7, folders: []rawFolder{{ID: "fav", Type: "Favorites"}, {ID: "f1", Name: "Uma", Type: "UserCreated"}, {ID: "sys", Type: "RecentChats"}, {ID: "f2", Name: "Outra", Type: "UserCreated"}},
		order: []string{"fav", "f1", "sys", "f2"}}
	m := &sidebarModel{t: t, b: b, p: p, s: s, r: rand.New(rand.NewSource(seed))}
	p.mu.Lock()
	p.hook = func(method, u, body string, again bool) (int, string) {
		if method != "GET" && strings.Contains(u, "/conversationFolders") && m.no > 0 {
			if m.no--; m.no == 0 {
				return 403, "null"
			}
		}
		return s.answer(method, u, body, again)
	}
	p.mu.Unlock()
	l, err := b.remote.readFolders(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b.filed(l)
	c, err := b.Session().NewClient()
	if err != nil {
		t.Fatal(err)
	}
	svc := core.New(c, store.New(t.TempDir()))
	t.Cleanup(svc.Shutdown)
	svc.NotSlack = true
	svc.FixedSection, svc.HomeSection = b.FixedSection, b.HomeSection
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := svc.Boot(ctx); err != nil {
		t.Fatal(err)
	}
	svc.SetRealtime(true)
	eventually(t, "no socket", func() bool { return b.Session().FS.Sockets() > 0 })
	m.svc = svc
	for _, conv := range []string{chatID, "19:m@thread.v2", "19:t@thread.tacv2"} {
		if id, ok := b.idOf(conv); ok {
			m.chats = append(m.chats, id)
		}
	}
	if len(m.chats) != 3 {
		t.Fatalf("conversations %v", m.chats)
	}
	m.chats = append(m.chats, calConv)
	ids, _ := m.shown()
	m.known = map[[2]string]bool{}
	m.learn(ids, "")
	if w := m.wrong(); w != "" {
		t.Fatalf("to begin with: %s", w)
	}
	for range 40 {
		what := m.step()
		if what == "" {
			continue
		}
		m.done = append(m.done, what)
		ok := false
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end) && !ok; time.Sleep(2 * time.Millisecond) {
			ok = m.wrong() == ""
		}
		ids, _ := m.shown()
		m.learn(ids, "")
		if !ok {
			ids, in := m.shown()
			t.Fatalf("seed %d, after %d things: %s\nshown %v %v\nTeams %v %+v\n%s", seed, len(m.done), m.wrong(), ids, in, s.order, s.folders, strings.Join(m.done, "\n"))
		}
	}
}
