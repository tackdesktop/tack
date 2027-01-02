package teams

import (
	"encoding/json"
	"log"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/huddle"
)

// A huddle in the viewer's own chat is a test: nobody is rung, Teams' echo
// service comes, and it is over once it leaves.
func TestHuddleWithOneself(t *testing.T) {
	b, page, call := serveRemoteAs(t, true)
	m := &groupMixer{t: t, b: b, refuse: map[int]int{}}
	var asked, left atomic.Int32
	page.mu.Lock()
	page.hook = func(method, u, body string, keep bool) (int, string) {
		if method == "POST" && strings.HasSuffix(u, "/v1/threads") { // the chat with it, the first time
			return 201, `{}`
		}
		switch u {
		case callService:
			code, _ := m.hook(method, u, body, keep)
			return code, `{"links":{"leave":"` + mixerAt + `leave","addParticipantAndModality":"` + mixerAt + `add"}}`
		case mixerAt + "add":
			if strings.Contains(body, echoBot) {
				asked.Add(1)
			}
			return 200, `{}`
		case mixerAt + "leave":
			left.Add(1)
			return 200, `{}`
		}
		return m.hook(method, u, body, keep)
	}
	page.mu.Unlock()
	b.rung(`{"channel":"endpoint","endpointId":"e1","trouterUri":"https://x.trouter.teams.microsoft.com:3443/v4/f/abc//unifiedPresenceService"}`)
	ch, ok := b.idOf(notesID)
	if !ok {
		b.umu.Lock()
		ch = "DNOTES"
		b.members[ch], b.convs[ch], b.byConv[notesID] = []string{demo.SelfID}, notesID, ch
		b.umu.Unlock()
	}
	if r := call("rooms.join", "channel_id", ch); r["ok"] != true {
		t.Fatalf("%v", r)
	}
	s, err := huddle.Join(t.Context(), huddle.Options{Client: roomCaller{}, SelfID: demo.SelfID, Device: huddle.NewToneDevice(440),
		Line: b.Line, Logf: func(f string, a ...any) { log.Printf(f, a...) }}, ch)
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
	until("the echo service wasn't asked", func() bool { return asked.Load() == 1 })
	m.mu.Lock()
	placed, _ := json.Marshal(m.placed)
	m.mu.Unlock()
	if p := string(placed); !strings.Contains(p, `"to":[]`) || !strings.Contains(p, "UserInitiatedTestCall") {
		t.Errorf("somebody was rung: %s", p)
	}
	m.roster(obj{echoBot: inCall("", 414, 0, 0)})
	until("the echo service didn't come", func() bool {
		u, _ := b.person(b.userID(echoBot))
		return u.Name == tr("Teste de som") && slices.ContainsFunc(s.State().Participants, func(p huddle.Participant) bool { return p.UserID == b.userID(echoBot) })
	})
	if s.CanInvite() {
		t.Error("people can be asked into a test")
	}
	m.roster(obj{echoBot: obj{"state": "inactive"}})
	until("the huddle goes on alone", func() bool { return s.State().Phase == huddle.Ended })
	until("Teams thinks it goes on", func() bool { return left.Load() == 1 })
}
