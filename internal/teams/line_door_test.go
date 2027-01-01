package teams

import (
	"context"
	"encoding/json"
	"log"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/huddle"
)

// Who waits in the lobby is told to who runs the meeting, and is let in or turned
// away; the others can be muted and removed. Who only attends sees none of it.
func TestTheLobby(t *testing.T) {
	defer func(d time.Duration) { doorWait = d }(doorWait)
	doorWait = time.Second
	b, page, _ := serveRemoteAs(t, true)
	m := &groupMixer{t: t, b: b, refuse: map[int]int{}, sound: true}
	type post struct {
		what string
		body map[string]any
	}
	var (
		mu    sync.Mutex
		posts []post
	)
	at := func(name string) string { return mixerAt + name }
	page.mu.Lock()
	page.hook = func(method, u, body string, fresh bool) (int, string) {
		for _, name := range []string{"mute", "removeParticipant", "admit"} {
			if u == at(name) {
				p := post{what: name}
				_ = json.Unmarshal([]byte(body), &p.body)
				mu.Lock()
				posts = append(posts, p)
				mu.Unlock()
				return 202, `{}`
			}
		}
		status, answer := m.hook(method, u, body, fresh)
		if u == callService {
			answer = strings.Replace(answer, `{"links":{`, `{"links":{"mute":"`+at("mute")+`","removeParticipant":"`+at("removeParticipant")+`",`, 1)
		}
		return status, answer
	}
	page.mu.Unlock()
	b.rung(`{"channel":"endpoint","endpointId":"e1","trouterUri":"https://x.trouter.teams.microsoft.com:3443/v4/f/abc//unifiedPresenceService"}`)
	const ch = "GGROUP"
	b.meet("8:orgid:ana", "Ana")
	ana := b.userID("8:orgid:ana")
	b.umu.Lock()
	b.members[ch], b.convs[ch] = []string{demo.SelfID, ana}, "19:g@thread.v2"
	b.umu.Unlock()
	s, err := huddle.Join(context.Background(), huddle.Options{Client: roomCaller{}, SelfID: demo.SelfID, Device: huddle.NewToneDevice(440),
		Line: func(string) huddle.Line { return b.newLine(ch) }, Logf: func(f string, a ...any) { log.Printf(f, a...) }}, ch)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Leave)
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: %+v", what, s.State())
			}
		}
	}
	last := func(n int) post {
		t.Helper()
		var p post
		until("nothing asked of the call", func() bool {
			mu.Lock()
			defer mu.Unlock()
			if len(posts) == n {
				p = posts[n-1]
			}
			return len(posts) == n
		})
		return p
	}
	until("never connected", func() bool { return s.State().Phase == huddle.Connected })

	ctx := context.Background()
	me := b.tenant.Self
	self := func(role string) obj {
		return obj{"state": "active", "meetingRole": role, "details": obj{"displayName": "Me"}, "endpoints": obj{"e1": obj{"call": obj{"mediaStreams": []obj{{"type": "audio", "direction": "sendrecv"}}}}}}
	}
	outside := func(name string) obj {
		return obj{"state": "active", "details": obj{"displayName": name}, "endpoints": obj{"x": obj{"lobby": obj{"mediaStreams": []obj{}}}}}
	}
	inside := func(name string, source int) obj {
		return obj{"state": "active", "details": obj{"displayName": name}, "endpoints": obj{"x": obj{"call": obj{"mediaStreams": []obj{{"type": "audio", "sourceId": source, "direction": "sendrecv"}}}}}}
	}
	tell := func(body obj) { // about the call, not only its people
		m.mu.Lock()
		at := m.calls["roster"]
		m.mu.Unlock()
		m.push(at, body)
	}
	bia, caio := b.userID("8:orgid:bia"), b.userID("8:orgid:caio")
	knocking := func(want ...string) func() bool {
		return func() bool { return slices.Equal(s.State().Knocking, want) }
	}

	// an attendee is told nothing, and can do nothing
	m.roster(obj{me: self("attendee"), "8:orgid:ana": inside("Ana", 11), "8:orgid:bia": outside("Bia")})
	until("an attendee mutes the others", func() bool { return len(s.State().Participants) == 2 && !s.CanMutePeople() })
	if k := s.State().Knocking; len(k) != 0 || s.CanMutePeople() || s.CanRemovePeople() {
		t.Errorf("an attendee: %v, mutes %v, removes %v", k, s.CanMutePeople(), s.CanRemovePeople())
	}
	// a presenter gets the door's address with the change
	tell(obj{"links": obj{"admit": at("admit")}, "participants": obj{me: self("presenter"), "8:orgid:caio": outside("Caio")}})
	until("nobody asks", knocking(bia, caio))
	if !s.CanMutePeople() || !s.CanRemovePeople() {
		t.Error("a presenter can't mute or remove")
	}
	// where only organizers do
	tell(obj{"meetingDetails": obj{"meetingCapability": obj{"usersCanAdmitFromLobby": "OrganizerAndCoOrganizersOnly"}}})
	until("a presenter lets people in where only organizers may", knocking())
	m.roster(obj{me: self("organizer")})
	until("the organizer isn't told", knocking(bia, caio))

	// let in: done once they are in the call
	done := make(chan error, 1)
	go func() { done <- s.Admit(ctx, bia) }()
	p := last(1)
	who := p.body["participants"].(map[string]any)
	links := p.body["links"].(map[string]any)
	if to := who["to"].([]any); p.what != "admit" || len(to) != 1 || to[0].(map[string]any)["id"] != "8:orgid:bia" || to[0].(map[string]any)["displayName"] != "Bia" ||
		who["from"].(map[string]any)["id"] != me || links["admitSuccess"] == nil || links["admitFailure"] == nil {
		t.Errorf("asked %+v", p)
	}
	select {
	case err := <-done:
		t.Fatalf("over before Bia came in: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	m.roster(obj{"8:orgid:bia": inside("Bia", 12)})
	if err := <-done; err != nil {
		t.Error(err)
	}
	until("Bia isn't in the call, or still asks", func() bool { return len(s.State().Participants) == 3 && knocking(caio)() })

	// who left meanwhile, whom the call can't let in, and what it never answers
	go func() { done <- s.Admit(ctx, caio) }()
	p = last(2)
	m.push(p.body["links"].(map[string]any)["admitFailure"].(string), obj{"participants": obj{"8:orgid:caio": obj{}}})
	if err := <-done; err == nil {
		t.Error("the call refused it")
	}
	go func() { done <- s.Admit(ctx, caio) }()
	last(3)
	m.roster(obj{"8:orgid:caio": obj{"state": "inactive"}})
	if err := <-done; err == nil {
		t.Error("they had left")
	}
	until("who left still asks", knocking())
	m.roster(obj{"8:orgid:caio": outside("Caio")})
	until("back again", knocking(caio))
	if err := s.Admit(ctx, caio); err == nil {
		t.Error("the call never showed them")
	}
	last(4)

	// turned away: off the list before the call says so
	go func() { done <- s.Decline(ctx, caio) }()
	if p = last(5); p.what != "removeParticipant" {
		t.Errorf("turned away by %+v", p)
	}
	if k := s.State().Knocking; len(k) != 0 {
		t.Errorf("still asking: %v", k)
	}
	m.roster(obj{"8:orgid:caio": outside("Caio"), "8:orgid:davi": outside("Davi")})
	until("turned away, and asking again as somebody else comes", knocking(b.userID("8:orgid:davi")))
	m.roster(obj{"8:orgid:caio": obj{"state": "inactive"}})
	if err := <-done; err != nil {
		t.Error(err)
	}
	if err := s.Decline(ctx, b.userID("8:orgid:davi")); err == nil {
		t.Error("the call never showed it")
	}
	until("whom the call didn't turn away is nowhere", knocking(b.userID("8:orgid:davi")))
	last(6)

	// muted, and removed
	var them huddle.Participant
	for _, q := range s.State().Participants {
		if q.UserID == bia {
			them = q
		}
	}
	if err := s.MutePerson(ctx, them); err != nil {
		t.Error(err)
	}
	p = last(7)
	raw, _ := json.Marshal(p.body["muteParticipants"])
	if p.what != "mute" || p.body["scope"] != "specified" || string(raw) != `[{"id":"8:orgid:bia"}]` {
		t.Errorf("muted by %+v", p)
	}
	go func() { done <- s.RemovePerson(ctx, bia) }()
	last(8)
	m.roster(obj{"8:orgid:bia": inside("Bia", 12)}) // about something else
	select {
	case err := <-done:
		t.Fatalf("over before Bia left: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	m.roster(obj{"8:orgid:bia": nil})
	if err := <-done; err != nil {
		t.Error(err)
	}
	until("Bia is still there", func() bool { return len(s.State().Participants) == 2 })
	if err := s.RemovePerson(ctx, bia); err == nil {
		t.Error("removed somebody who isn't there")
	}
}

func TestWhom(t *testing.T) {
	for raw, want := range map[string][]string{
		`{"participants":["8:a","8:b"]}`:        {"8:a", "8:b"},
		`{"participants":[{"id":"8:a"}]}`:       {"8:a"},
		`{"participants":{"8:a":{"code":403}}}`: {"8:a"},
		`{"participantInfos":[{"id":"8:a"}]}`:   {"8:a"},
		`{"participants":null}`:                 nil,
		`{}`:                                    nil,
		`[]`:                                    nil,
	} {
		if got := whom(json.RawMessage(raw)); !slices.Equal(got, want) {
			t.Errorf("%s: %v", raw, got)
		}
	}
}

// Whom the viewer turns away asks again only where they are waiting still, and
// what is asked twice, or can't be asked, changes nothing.
func TestTurnedAwayMeanwhile(t *testing.T) {
	b, page, _ := serveRemoteAs(t, true)
	b.meet("8:orgid:caio", "Caio")
	caio := b.userID("8:orgid:caio")
	l := b.newLine("GGROUP")
	wait := func() {}
	page.mu.Lock()
	page.hook = func(_, u, _ string, _ bool) (int, string) {
		if u == mixerAt+"remove" {
			wait()
			return 404, `{}`
		}
		return 0, ""
	}
	page.mu.Unlock()
	asks := func() bool { l.mu.Lock(); defer l.mu.Unlock(); return slices.Contains(l.door.knocks, "8:orgid:caio") }
	ctx := context.Background()
	l.door.knocks = []string{"8:orgid:caio"}
	if err := l.Remove(ctx, caio); err == nil || !asks() {
		t.Errorf("no way to ask: %v, asks %v", err, asks())
	}
	l.links["removeParticipant"] = mixerAt + "remove"
	if err := l.Remove(ctx, caio); err == nil || !asks() {
		t.Errorf("the call refused it: %v, asks %v", err, asks())
	}
	l.door.asked = map[string]doorAsk{"8:orgid:caio": {in: true, done: make(chan error, 1)}}
	if err := l.Remove(ctx, caio); err != huddle.ErrAsked || !asks() {
		t.Errorf("being let in: %v, asks %v", err, asks())
	}
	l.door.asked = nil
	wait = func() { l.mu.Lock(); l.at("8:orgid:caio", false, false); l.mu.Unlock() }
	if err := l.Remove(ctx, caio); err != nil || asks() {
		t.Errorf("gone meanwhile: %v, asks %v", err, asks())
	}
	l.door.knocks = []string{"8:orgid:caio"}
	wait = func() {
		l.mu.Lock()
		l.at("8:orgid:caio", false, true)
		l.people["8:orgid:caio"] = huddle.LinePerson{User: caio}
		l.mu.Unlock()
	}
	if err := l.Remove(ctx, caio); err == nil || asks() {
		t.Errorf("somebody else let them in: %v, asks %v", err, asks())
	}
}

func TestMeetingRole(t *testing.T) {
	l := &line{}
	for _, c := range []struct {
		role  string
		roles []string
		want  string
	}{{"", nil, ""}, {"Organizer", nil, "organizer"}, {"", nil, "organizer"}, {"presenter", []string{"attendee"}, "attendee"}, {"", []string{"Presenter"}, "presenter"}, {"coOrganizer", nil, "coorganizer"}} {
		if l.standing(c.role, c.roles); l.door.role != c.want {
			t.Errorf("%q %q: %q", c.role, c.roles, l.door.role)
		}
	}
}
