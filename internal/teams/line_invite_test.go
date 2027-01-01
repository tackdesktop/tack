package teams

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/huddle"
)

// Somebody rung into a call going on is there as invited until they come,
// decline or don't answer.
func TestInviteIntoCall(t *testing.T) {
	b, page, _ := serveRemoteAs(t, true)
	m := &groupMixer{t: t, b: b, refuse: map[int]int{}, sound: true}
	var (
		mu    sync.Mutex
		added []string
	)
	page.mu.Lock()
	page.hook = func(method, u, body string, fresh bool) (int, string) {
		if u == mixerAt+"add" {
			mu.Lock()
			defer mu.Unlock()
			added = append(added, body)
			return 200, `{}`
		}
		status, answer := m.hook(method, u, body, fresh)
		if u == callService {
			answer = strings.Replace(answer, `{"links":{`, `{"links":{"addParticipantAndModality":"`+mixerAt+`add",`, 1)
		}
		return status, answer
	}
	page.mu.Unlock()
	b.rung(`{"channel":"endpoint","endpointId":"e1","trouterUri":"https://x.trouter.teams.microsoft.com:3443/v4/f/abc//unifiedPresenceService"}`)
	const ch = "GGROUP"
	for _, n := range []string{"Ana", "Bia", "Caio", "Davi"} {
		b.meet("8:orgid:"+strings.ToLower(n), n)
	}
	id := func(n string) string { return b.userID("8:orgid:" + n) }
	b.umu.Lock()
	b.members[ch], b.convs[ch] = []string{demo.SelfID, id("ana"), id("bia")}, "19:g@thread.v2"
	b.umu.Unlock()
	var l *line
	s, err := huddle.Join(context.Background(), huddle.Options{Client: roomCaller{}, SelfID: demo.SelfID, Device: huddle.NewToneDevice(440),
		Line: func(string) huddle.Line { l = b.newLine(ch); return l },
		Logf: func(f string, a ...any) { log.Printf(f, a...) }}, ch)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Leave)
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: %+v, %v", what, s.State(), l.rung())
			}
		}
	}
	if s.CanInvite() {
		t.Error("offered before the call goes through")
	}
	until("never connected", func() bool { return s.State().Phase == huddle.Connected && s.CanInvite() })
	m.roster(obj{"8:orgid:ana": inCall("Ana", 11, 0, 0)})
	until("Ana isn't there", func() bool { l.mu.Lock(); defer l.mu.Unlock(); return len(l.people) == 1 })

	if err := s.Invite(context.Background(), []string{id("ana"), id("caio"), id("davi")}); err != nil {
		t.Fatal(err)
	}
	var sent struct {
		People struct {
			To []struct {
				ID   string `json:"id"`
				Call string `json:"participantId"`
			} `json:"to"`
		} `json:"participants"`
		Chat struct {
			Thread string `json:"threadId"`
		} `json:"groupChat"`
		Links map[string]string `json:"links"`
	}
	mu.Lock()
	err = json.Unmarshal([]byte(added[0]), &sent)
	mu.Unlock()
	if err != nil || len(sent.People.To) != 2 || sent.People.To[0].ID != "8:orgid:caio" || sent.People.To[1].Call == "" || sent.Chat.Thread != "19:g@thread.v2" {
		t.Errorf("%v %+v", err, sent)
	}
	if got := l.rung(); len(got) != 2 || got[id("caio")] != "pending" {
		t.Errorf("rung %v", got)
	}
	if err := s.Invite(context.Background(), []string{id("caio")}); err == nil {
		t.Error("rung twice")
	}
	m.roster(obj{"8:orgid:caio": inCall("Caio", 12, 0, 0)})
	until("Caio is still being rung", func() bool { return len(l.rung()) == 1 })
	m.push(sent.Links["addParticipantFailure"], obj{"participantInfos": []obj{{"id": "8:orgid:davi", "code": 603}}})
	until("Davi declined, and is still being rung", func() bool { return len(l.rung()) == 0 })
	if err := s.Invite(context.Background(), []string{id("davi")}); err != nil { // and may be asked again
		t.Error(err)
	}
	m.push(sent.Links["addParticipantFailure"], obj{"participants": []string{"8:orgid:davi"}})
	until("the older kind of notice", func() bool { return len(l.rung()) == 0 })
}

// Somebody else in a call between two makes it a group's: their conversation is
// made first, once.
func TestInviteIntoCallOfTwo(t *testing.T) {
	b, page, _ := serveRemoteAs(t, true)
	for _, n := range []string{"ana", "bia", "caio"} {
		b.meet("8:orgid:"+n, n)
	}
	ana, bia, caio := b.userID("8:orgid:ana"), b.userID("8:orgid:bia"), b.userID("8:orgid:caio")
	const ch = "DANA"
	b.umu.Lock()
	b.members[ch], b.convs[ch] = []string{demo.SelfID, ana}, "19:one@unq.gbl.spaces"
	b.umu.Unlock()
	var made, joined, added []string
	page.mu.Lock()
	page.hook = func(method, u, body string, _ bool) (int, string) {
		switch {
		case method == "POST" && strings.HasSuffix(u, "/v1/threads"):
			made = append(made, body)
			return 201, `{"threadId":"19:three@thread.v2"}`
		case method == "PUT" && strings.HasSuffix(u, "/members"):
			joined = append(joined, u+" "+body)
			return 200, `{}`
		case u == mixerAt+"add":
			added = append(added, body)
			return 200, `{}`
		}
		return 0, ""
	}
	page.mu.Unlock()
	l := b.newLine(ch)
	l.up, l.over, l.direct = true, true, true
	l.links["addParticipantAndModality"] = mixerAt + "add"
	l.people["8:orgid:ana"] = huddle.LinePerson{User: ana}
	if err := l.Invite(context.Background(), []string{bia}); err != nil {
		t.Fatal(err)
	}
	// while Bia's phone rings, somebody else: in the same conversation
	if err := l.Invite(context.Background(), []string{caio}); err != nil {
		t.Fatal(err)
	}
	// Bia declines, and is called again: her first minute no longer counts
	l.mu.Lock()
	first := l.asked["8:orgid:bia"].since
	l.mu.Unlock()
	l.quiet([]string{"8:orgid:bia"}, time.Time{})
	time.Sleep(time.Millisecond)
	if err := l.Invite(context.Background(), []string{bia}); err != nil {
		t.Fatal(err)
	}
	if l.quiet([]string{"8:orgid:bia"}, first); len(l.rung()) != 2 {
		t.Errorf("rung %v", l.rung())
	}
	page.mu.Lock()
	defer page.mu.Unlock()
	if len(joined) != 1 || !strings.Contains(joined[0], "three") || !strings.Contains(joined[0], "8:orgid:caio") {
		t.Errorf("added to it: %q", joined)
	}
	if len(added) == 3 && strings.Contains(added[1], `"threadId":"19:three@thread.v2"`) {
		added = added[:1]
	}
	if len(made) != 1 || !strings.Contains(made[0], "8:orgid:ana") || !strings.Contains(made[0], "8:orgid:bia") {
		t.Errorf("conversations made: %q", made)
	}
	if len(added) != 1 || !strings.Contains(added[0], `"threadId":"19:three@thread.v2"`) || strings.Contains(added[0], `"id":"8:orgid:ana"`) {
		t.Errorf("rung: %q", added)
	}
}
