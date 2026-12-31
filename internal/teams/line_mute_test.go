package teams

import (
	"context"
	"log"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/huddle"
)

// Muted by somebody, the viewer's microphone is off here too and they are told;
// turning it on asks the call to let it through.
func TestMutedBySomebody(t *testing.T) {
	b, page, _ := serveRemoteAs(t, true)
	m := &groupMixer{t: t, b: b, refuse: map[int]int{}, sound: true}
	var (
		mu     sync.Mutex
		posts  []string
		refuse bool
		told   int
	)
	page.mu.Lock()
	page.hook = func(method, u, body string, fresh bool) (int, string) {
		if u == mixerAt+"unmute" {
			mu.Lock()
			defer mu.Unlock()
			posts = append(posts, body)
			if refuse {
				return 403, `{}`
			}
			return 200, `{}`
		}
		status, answer := m.hook(method, u, body, fresh)
		if u == callService {
			answer = strings.Replace(answer, `{"links":{`, `{"links":{"unmute":"`+mixerAt+`unmute",`, 1)
		}
		return status, answer
	}
	page.mu.Unlock()
	b.rung(`{"channel":"endpoint","endpointId":"e1","trouterUri":"https://x.trouter.teams.microsoft.com:3443/v4/f/abc//unifiedPresenceService"}`)
	const ch = "GGROUP"
	b.meet("8:orgid:ana", "Ana")
	b.meet("8:orgid:bia", "Bia")
	ana := b.userID("8:orgid:ana")
	b.umu.Lock()
	b.members[ch], b.convs[ch] = []string{demo.SelfID, ana, b.userID("8:orgid:bia")}, "19:g@thread.v2"
	b.umu.Unlock()
	s, err := huddle.Join(context.Background(), huddle.Options{Client: roomCaller{}, SelfID: demo.SelfID, Device: huddle.NewToneDevice(440),
		Line: func(string) huddle.Line { return b.newLine(ch) },
		OnPeer: func(ev huddle.PeerEvent) {
			if ev.Message.MuteRequest != nil && ev.Message.MuteRequest.PeerID == ev.SelfAttendeeID {
				mu.Lock()
				told++
				mu.Unlock()
			}
		},
		Logf: func(f string, a ...any) { log.Printf(f, a...) }}, ch)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Leave)
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: %+v", what, s.State())
			}
		}
	}
	count := func() (asked, said int) { mu.Lock(); defer mu.Unlock(); return len(posts), told }
	until("never connected", func() bool { return s.State().Phase == huddle.Connected })
	who := func(name, endpoint string, muted bool, version int) obj {
		return obj{"state": "active", "details": obj{"displayName": name}, "endpoints": obj{endpoint: obj{"endpointState": obj{"state": obj{"isMuted": false}},
			"call": obj{"serverMuteVersion": version, "mediaStreams": []obj{{"type": "audio", "sourceId": 10 + version, "direction": "sendrecv", "serverMuted": muted}}}}}}
	}
	me := b.tenant.Self
	m.roster(obj{me: who("Me", "e1", false, 1), "8:orgid:ana": who("Ana", "a1", true, 1)})
	until("Ana isn't muted", func() bool {
		for _, p := range s.State().Participants {
			if p.UserID == ana {
				return p.Muted
			}
		}
		return false
	})
	if s.State().Muted {
		t.Fatal("muted by a list that says otherwise")
	}
	m.roster(obj{me: who("Me", "e1", true, 2)})
	until("the microphone stayed on", func() bool { return s.State().Muted })
	if asked, said := count(); asked != 0 || said != 1 {
		t.Errorf("asked %d, told %d", asked, said)
	}
	s.SetMuted(false)
	until("the call wasn't asked", func() bool { asked, _ := count(); return asked == 1 })
	for _, part := range []string{`"mediaTypes":["audio"]`, `"id":"` + me + `"`, `"endpointId":"e1"`} {
		if !strings.Contains(posts[0], part) {
			t.Errorf("no %s in %s", part, posts[0])
		}
	}
	m.roster(obj{me: who("Me", "e1", true, 2)}) // from before
	time.Sleep(100 * time.Millisecond)
	if s.State().Muted {
		t.Error("an older list muted it again")
	}
	m.roster(obj{me: who("Me", "e1", false, 3)})
	s.SetMuted(true)
	s.SetMuted(false)
	time.Sleep(100 * time.Millisecond)
	if asked, _ := count(); asked != 1 {
		t.Errorf("asked for the viewer's own switch: %d", asked)
	}
	// where only the organizer may
	mu.Lock()
	refuse = true
	mu.Unlock()
	m.roster(obj{me: who("Me", "e1", true, 4)})
	until("muted again", func() bool { return s.State().Muted })
	s.SetMuted(false)
	until("the microphone shows on, and nobody hears it", func() bool { asked, said := count(); return asked == 2 && said == 3 && s.State().Muted })
}
