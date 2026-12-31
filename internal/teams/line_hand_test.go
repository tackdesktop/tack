package teams

import (
	"context"
	"encoding/json"
	"log"
	"maps"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/huddle"
)

// The names are Slack's on our side and Teams' on theirs, aliases and tones too.
func TestCallReactions(t *testing.T) {
	for name, want := range map[string]string{"+1": "like", "thumbsup": "like", "+1::skin-tone-3": "like", "-1": "no", "tada": "celebrate",
		"heart": "heart", "clap": "applause", "joy": "facewithtearsofjoy", "rocket": "rocket"} {
		if got, ok := callReaction(name); !ok || got != want {
			t.Errorf("%s goes as %q", name, got)
		}
	}
	for _, name := range []string{"pizza", "our_own_emoji", ""} {
		if got, ok := callReaction(name); ok {
			t.Errorf("%q goes as %q, which Teams doesn't show", name, got)
		}
	}
	for key, want := range map[string]string{"love": "heart", "thumbsdown": "-1", "celebrate": "tada"} {
		if got := callReactions().slack[key]; got != want {
			t.Errorf("%s comes as %q", key, got)
		}
	}
	for key, name := range callReactions().slack {
		if back, ok := callReaction(name); !ok || callReactions().slack[back] != name {
			t.Errorf("%s comes as %s, which goes as %q", key, name, back)
		}
	}
}

// A raised hand and reactions reach the call and come from it, and a hand that
// didn't get there comes down.
func TestHandsAndReactions(t *testing.T) {
	b, page, _ := serveRemoteAs(t, true)
	m := &groupMixer{t: t, b: b, refuse: map[int]int{}, sound: true}
	var (
		mu     sync.Mutex
		posts  = map[string][]string{}
		refuse bool
		silent bool     // about the number of a raised hand
		slow   chan int // what a raised hand is answered with, when it comes
		says   string   // where the call passes messages on
	)
	posted := func(what string) string {
		mu.Lock()
		defer mu.Unlock()
		if n := len(posts[what]); n > 0 {
			return posts[what][n-1]
		}
		return ""
	}
	page.mu.Lock()
	page.hook = func(method, u, body string, fresh bool) (int, string) {
		what, ok := strings.CutPrefix(u, mixerAt)
		mu.Lock()
		defer mu.Unlock()
		if c := slow; what == "publish" && c != nil {
			posts[what] = append(posts[what], body)
			mu.Unlock()
			status := <-c
			mu.Lock()
			return status, `{"publishStateResponse":{"stateId":"s9"}}`
		}
		switch {
		case ok && (what == "publish" || what == "remove" || what == "say"):
			posts[what] = append(posts[what], body)
			if refuse {
				return 403, `{}`
			}
			if what == "publish" && silent {
				return 200, `{}`
			}
			if what == "publish" {
				return 200, `{"publishStateResponse":{"stateId":"s1"}}`
			}
			return 200, `{}`
		case u == callService:
			var o struct {
				C struct {
					Links map[string]string `json:"links"`
				} `json:"conversationRequest"`
			}
			_ = json.Unmarshal([]byte(body), &o)
			says = o.C.Links["receiveMessage"]
			m.hook(method, u, body, fresh)
			return 200, `{"links":{"leave":"` + mixerAt + `leave","publishState":"` + mixerAt + `publish","removeState":"` + mixerAt + `remove","sendMessage":"` + mixerAt + `say"}}`
		}
		return m.hook(method, u, body, fresh)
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
	person := func(id string) (p huddle.Participant) {
		for _, p = range s.State().Participants {
			if p.UserID == id {
				return p
			}
		}
		return huddle.Participant{}
	}
	hand := func(rank int, id string) obj {
		return obj{"publishedStates": []obj{{"stateType": "raiseHands", "stateId": id, "typeRank": rank, "content": obj{}}}}
	}
	with := func(p, more obj) obj {
		p = maps.Clone(p)
		maps.Copy(p, more)
		return p
	}
	if stickers, up, reactions := s.Offers(); stickers || !up || !reactions {
		t.Errorf("before the call goes through: %v %v %v", stickers, up, reactions)
	}
	if s.State().Phase != huddle.Connected { // it waits for the call
		if err := s.SetSticker(huddle.RaisedHand); err != nil || s.Sticker() == "" {
			t.Errorf("a hand raised while it rings: %v", err)
		}
		until("the hand that waited wasn't raised", func() bool { return posted("publish") != "" })
		until("and lowered", func() bool { return s.SetSticker("") == nil && posted("remove") != "" })
	}
	until("never connected", func() bool { return s.State().Phase == huddle.Connected })
	if stickers, up, reactions := s.Offers(); stickers || !up || !reactions {
		t.Errorf("a call with both: %v %v %v", stickers, up, reactions)
	}

	// theirs
	m.roster(obj{"8:orgid:ana": with(inCall("Ana", 11, 0, 0), hand(2, "a1"))})
	until("Ana's hand isn't up", func() bool { return person(ana).Sticker == huddle.RaisedHand && person(ana).StickerTS == 2 })
	m.roster(obj{"8:orgid:ana": inCall("Ana", 11, 0, 0)})
	until("Ana's hand stayed", func() bool { return person(ana).Sticker == "" })
	mu.Lock()
	at := says
	mu.Unlock()
	m.push(at, obj{"messageContent": []obj{
		{"operationId": "o1", "type": "Reaction", "from": obj{"id": "8:orgid:ana"}, "payload": obj{"values": []obj{{"id": "1", "name": "love", "count": 1}}}},
		{"operationId": "o2", "type": "Reaction", "from": obj{"id": b.tenant.Self}, "payload": obj{"values": []obj{{"id": "2", "name": "like", "count": 1}}}},
		{"operationId": "o3", "type": "SomethingElse", "from": obj{"id": "8:orgid:ana"}, "payload": "text"}}})
	until("Ana's reaction didn't show", func() bool { return person(ana).Reaction == "heart" })
	if r := person(demo.SelfID).Reaction; r != "" {
		t.Errorf("our own reaction came back as another: %s", r)
	}

	// ours
	if err := s.SetSticker("coffee"); err == nil || person(demo.SelfID).Sticker != "" {
		t.Error("a sticker the others don't see is on")
	}
	if err := s.SetSticker("raised_hand::skin-tone-4"); err != nil || person(demo.SelfID).Sticker != "raised_hand::skin-tone-4" {
		t.Fatalf("%v, %+v", err, person(demo.SelfID))
	}
	for _, part := range []string{`"stateType":"raiseHands"`, `"level":"user"`, `"content":{}`, `"sequenceNumber":`, `"id":"` + b.tenant.Self + `"`} {
		if !strings.Contains(posted("publish"), part) {
			t.Errorf("no %s in %s", part, posted("publish"))
		}
	}
	m.roster(obj{b.tenant.Self: inCall("Me", 10, 0, 0), "8:orgid:ana": inCall("Ana", 11, 0, 0)}) // from before the call knew of it
	time.Sleep(100 * time.Millisecond)
	if person(demo.SelfID).Sticker == "" {
		t.Error("an older list lowered the hand")
	}
	m.roster(obj{b.tenant.Self: with(inCall("Me", 10, 0, 0), hand(1, "s1"))})
	if err := s.SetSticker(""); err != nil || !strings.Contains(posted("remove"), `"stateIds":["s1"]`) || !strings.Contains(posted("remove"), `"scope":"specified"`) {
		t.Errorf("%v: %s", err, posted("remove"))
	}
	if err := s.SetSticker(huddle.RaisedHand); err != nil {
		t.Fatal(err)
	}
	m.roster(obj{b.tenant.Self: with(inCall("Me", 10, 0, 0), hand(1, "s1"))})
	m.roster(obj{b.tenant.Self: inCall("Me", 10, 0, 0)}) // somebody lowered it
	until("our hand stayed after they lowered it", func() bool { return s.Sticker() == "" })

	// it is up there, and nobody said so here
	m.roster(obj{b.tenant.Self: with(inCall("Me", 10, 0, 0), hand(1, "s7"))})
	until("our hand is up only for the others", func() bool { return s.Sticker() == huddle.RaisedHand })
	if err := s.SetSticker(""); err != nil || !strings.Contains(posted("remove"), `"stateIds":["s7"]`) {
		t.Errorf("%v: %s", err, posted("remove"))
	}
	m.roster(obj{b.tenant.Self: with(inCall("Me", 10, 0, 0), hand(1, "s7"))}) // an older list
	time.Sleep(100 * time.Millisecond)
	if s.Sticker() != "" {
		t.Error("a list from before raised it again")
	}
	mu.Lock()
	silent = true
	mu.Unlock()
	if err := s.SetSticker(huddle.RaisedHand); err != nil || s.Sticker() == "" {
		t.Errorf("raised, and Teams didn't say its number: %v", err)
	}
	m.roster(obj{b.tenant.Self: with(inCall("Me", 10, 0, 0), hand(1, "s8"))})
	until("its number came with the list", func() bool {
		return s.SetSticker("") == nil && strings.Contains(posted("remove"), `"stateIds":["s8"]`)
	})

	// raised and lowered at once: the list that says it is up comes in between
	mu.Lock()
	slow = make(chan int)
	had := len(posts["publish"])
	mu.Unlock()
	sent := func(n int) func() bool {
		return func() bool { mu.Lock(); defer mu.Unlock(); return len(posts["publish"]) == n }
	}
	up, down := make(chan error, 1), make(chan error, 1)
	go func() { up <- s.SetSticker(huddle.RaisedHand) }()
	until("not raised", sent(had+1))
	go func() { down <- s.SetSticker("") }()
	until("not lowered here", func() bool { return s.Sticker() == "" })
	m.roster(obj{b.tenant.Self: with(inCall("Me", 10, 0, 0), hand(1, "s9"))})
	time.Sleep(100 * time.Millisecond)
	slow <- 200
	if e1, e2 := <-up, <-down; e1 != nil || e2 != nil || s.Sticker() != "" || !strings.Contains(posted("remove"), `"stateIds":["s9"]`) {
		t.Errorf("%v, %v, the hand is %q, %s", e1, e2, s.Sticker(), posted("remove"))
	}
	m.roster(obj{b.tenant.Self: inCall("Me", 10, 0, 0)})
	// raised, and only the answer is lost
	go func() { up <- s.SetSticker(huddle.RaisedHand) }()
	until("not raised", sent(had+2))
	m.roster(obj{b.tenant.Self: with(inCall("Me", 10, 0, 0), hand(1, "s10"))})
	time.Sleep(100 * time.Millisecond)
	slow <- 504
	if err := <-up; err != nil || s.Sticker() == "" {
		t.Errorf("%v: it is up for the others, and %q here", err, s.Sticker())
	}
	mu.Lock()
	slow = nil
	mu.Unlock()
	if err := s.SetSticker(""); err != nil || !strings.Contains(posted("remove"), `"stateIds":["s10"]`) {
		t.Errorf("%v: %s", err, posted("remove"))
	}

	if err := s.React("pizza", ""); err == nil || person(demo.SelfID).Reaction != "" {
		t.Error("a reaction the others don't see shows")
	}
	if err := s.React("tada", ""); err != nil || person(demo.SelfID).Reaction != "tada" {
		t.Errorf("%v, %+v", err, person(demo.SelfID))
	}
	until("the reaction wasn't sent", func() bool { return posted("say") != "" })
	for _, part := range []string{`"type":"Reaction"`, `"scope":"all"`, `"name":"celebrate"`, `"count":1`, `"operationId":"`} {
		if !strings.Contains(posted("say"), part) {
			t.Errorf("no %s in %s", part, posted("say"))
		}
	}

	mu.Lock()
	refuse = true
	mu.Unlock()
	if err := s.SetSticker(huddle.RaisedHand); err == nil || s.Sticker() != "" {
		t.Errorf("a hand nobody sees is up (%v)", err)
	}
	if err := s.React("heart", ""); err != nil {
		t.Error(err)
	}
	until("a reaction nobody saw stays", func() bool { return person(demo.SelfID).Reaction == "" })
}

// A call that gives no address for them doesn't offer them.
func TestCallWithoutHands(t *testing.T) {
	l := &line{links: map[string]string{}}
	if hand, reactions := l.Carries(); !hand || !reactions {
		t.Error("gone before the call said so")
	}
	l.up = true
	if hand, reactions := l.Carries(); hand || reactions {
		t.Error("offered in a call that doesn't take them")
	}
	l.links["sendMessage"] = "x"
	if hand, reactions := l.Carries(); hand || !reactions {
		t.Error(hand, reactions)
	}
}
