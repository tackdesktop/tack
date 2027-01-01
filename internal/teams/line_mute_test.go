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
		shown  []string      // what the others were told of the microphone, in order
		hold   chan struct{} // the call takes its time to unmute
	)
	page.mu.Lock()
	page.hook = func(method, u, body string, fresh bool) (int, string) {
		if u == mixerAt+"microphone" {
			mu.Lock()
			defer mu.Unlock()
			shown = append(shown, map[bool]string{true: "off", false: "on"}[strings.Contains(body, `"isMuted":true`)])
			return 200, `{}`
		}
		if u == mixerAt+"unmute" {
			mu.Lock()
			posts = append(posts, body)
			wait := hold
			mu.Unlock()
			if wait != nil {
				<-wait
			}
			mu.Lock()
			defer mu.Unlock()
			if refuse {
				return 403, `{}`
			}
			return 200, `{}`
		}
		status, answer := m.hook(method, u, body, fresh)
		if u == callService {
			answer = strings.Replace(answer, `{"links":{`, `{"links":{"updateEndpointState":"`+mixerAt+`microphone","unmute":"`+mixerAt+`unmute",`, 1)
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
	// what the others see last is how it is
	last := func() string {
		time.Sleep(100 * time.Millisecond)
		mu.Lock()
		defer mu.Unlock()
		return shown[len(shown)-1]
	}
	if got := last(); got != "off" {
		t.Errorf("refused, and the others see it %s", got)
	}
	wait := make(chan struct{})
	mu.Lock()
	refuse, hold = false, wait
	mu.Unlock()
	s.SetMuted(false)
	until("the call wasn't asked again", func() bool { asked, _ := count(); return asked == 3 })
	s.SetMuted(true)
	time.Sleep(50 * time.Millisecond)
	close(wait)
	if got := last(); got != "off" || !s.State().Muted {
		t.Errorf("turned off while the call was asked, and the others see it %s", got)
	}
}

// The call's word that the viewer is muted still counts once an older list can't
// say it; what it says of their phone never does.
func TestOwnMute(t *testing.T) {
	l := &line{}
	for _, c := range []struct {
		named bool
		of    int
		want  bool
	}{{false, 1, true}, {false, 2, false}, {true, 2, true}, {false, 1, false}} {
		if got := l.ownDevice(c.named, c.of); got != c.want {
			t.Errorf("%+v", c)
		}
	}
	m := &l.muted
	m.version, m.asked = 4, time.Now()
	l.ownMute(nil, true, 4)
	l.ownMute(nil, true, 3)
	if m.on {
		t.Fatal("a list from before muted it")
	}
	m.asked = time.Now().Add(-staleMute)
	l.ownMute(nil, true, 3)
	if m.on {
		t.Fatal("an older version muted it")
	}
	m.on = true // told already: no session here to tell
	l.ownMute(nil, true, 4)
	if !m.on {
		t.Error("the call says they are muted still")
	}
}
