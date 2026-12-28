package teams

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/huddle"
)

const planJoin = "https://teams.microsoft.com/l/meetup-join/19%3ameeting_plan%40thread.v2/0?context=%7b%22Tid%22%3a%22t-1%22%2c%22Oid%22%3a%22o-1%22%7d"

const codeJoin = "https://teams.microsoft.com/meet/234567890123?p=pw"

func TestMeetingOf(t *testing.T) {
	m, ok := meetingOf(planJoin)
	if want := (meetingAt{thread: "19:meeting_plan@thread.v2", message: "0", tenant: "t-1", organizer: "o-1"}); !ok || m != want {
		t.Errorf("%+v %v", m, ok)
	}
	if m, ok := meetingOf(codeJoin); !ok || m != (meetingAt{code: meetingCode{"234567890123", "pw", codeJoin}}) {
		t.Errorf("%+v %v", m, ok)
	}
	for _, u := range []string{"", "https://teams.microsoft.com/meet/", "https://teams.microsoft.com/meet/1/2", "https://teams.microsoft.com/meet/1%3f", "https://teams.microsoft.com/l/meetup-join/19%3ameeting_plan%40thread.v2/0",
		"https://teams.microsoft.com/l/meetup-join/19%3ameeting_plan%40thread.v2/0?context=%7b%22Tid%22%3a%22t-1%22%7d",
		"https://example.com/l/meetup-join/19%3ameeting_plan%40thread.v2/0?context=%7b%22Tid%22%3a%22t-1%22%2c%22Oid%22%3a%22o-1%22%7d"} {
		if m, ok := meetingOf(u); ok {
			t.Errorf("%q is %+v", u, m)
		}
	}
}

// A meeting's call opens on Teams web until the viewer chooses the app; then
// it goes to the meeting's place, rings nobody, and leaves out who waits.
func TestMeetingHere(t *testing.T) {
	b, page, call := serveRemoteAs(t, true)
	clip, err := os.ReadFile("../huddle/testdata/testsrc-320x180.h264")
	if err != nil {
		t.Fatal(err)
	}
	m := &groupMixer{t: t, b: b, refuse: map[int]int{}}
	page.mu.Lock()
	page.hook = m.hook
	page.mu.Unlock()
	opened := make(chan string, 4)
	b.OpenCall = func(u string) { opened <- u }
	b.rung(`{"channel":"endpoint","endpointId":"e1","trouterUri":"https://x.trouter.teams.microsoft.com:3443/v4/f/abc//unifiedPresenceService"}`)
	const ch = "GMEETING"
	b.meet("8:orgid:ana", "Ana")
	b.meet("8:orgid:bia", "Bia")
	ana, bia := b.userID("8:orgid:ana"), b.userID("8:orgid:bia")
	b.umu.Lock()
	b.members[ch], b.convs[ch], b.joins[ch] = []string{demo.SelfID, ana, bia}, "19:meeting_plan@thread.v2", planJoin
	b.umu.Unlock()
	if r := call("rooms.join", "channel_id", ch); r["ok"] == true {
		t.Fatalf("a meeting opened here unasked: %v", r)
	}
	if u := <-opened; u != planJoin {
		t.Errorf("opened %q", u)
	}
	b.umu.Lock()
	b.byConv["19:meeting_plan@thread.v2"] = ch
	b.umu.Unlock()
	started := make(chan string, 4)
	b.StartCall = func(ch string, _ func()) { started <- ch }
	b.LinkIn(planJoin)
	if u := <-opened; u != planJoin {
		t.Errorf("opened %q", u)
	}
	b.SetMeetingsHere(true)
	b.LinkIn(planJoin)
	other := strings.Replace(planJoin, "plan", "else", 1)
	b.LinkIn(other) // not a conversation of the viewer's
	if u, c := <-opened, <-started; u != other || c != ch {
		t.Errorf("opened %q, started %q", u, c)
	}
	r := call("rooms.join", "channel_id", ch)
	if room, _ := r["room"].(map[string]any); r["ok"] != true || room["last_invite_status_by_user"] != nil {
		t.Fatalf("%v", r)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.play(ctx, clip)
	s, err := huddle.Join(ctx, huddle.Options{Client: roomCaller{}, SelfID: demo.SelfID, Device: huddle.NewToneDevice(440),
		Line: func(string) huddle.Line { return b.Line(ch) }, Logf: func(f string, a ...any) { log.Printf(f, a...) }}, ch)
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
	until("never connected", func() bool { return s.State().Phase == huddle.Connected })
	m.mu.Lock()
	raw, _ := json.Marshal(obj{"chat": m.placed["groupChat"], "info": m.placed["meetingInfo"], "to": m.placed["participants"].(map[string]any)["to"],
		"quiet": m.placed["conversationRequest"].(map[string]any)["suppressDialout"]})
	m.mu.Unlock()
	if want := `{"chat":{"messageId":"0","threadId":"19:meeting_plan@thread.v2"},"info":{"organizerId":"o-1","tenantId":"t-1"},"quiet":true,"to":[]}`; string(raw) != want {
		t.Errorf("placed\n%s\nwant\n%s", raw, want)
	}
	m.roster(obj{"8:orgid:ana": inCall("Ana", 414, 415, 0),
		"8:orgid:bia": obj{"state": "active", "details": obj{"displayName": "Bia"}, "endpoints": obj{"e": obj{"lobby": obj{"x": 1}}}}})
	until("Ana doesn't show", func() bool {
		for _, v := range s.State().Videos {
			if v.UserID == ana && s.Frame(v.Key).Img != nil {
				return true
			}
		}
		return false
	})
	for _, p := range s.State().Participants {
		if p.UserID == bia {
			t.Error("someone in the lobby is in the call")
		}
	}
}

// A meeting's code leads to its conversation: asked once, without a call,
// and left. One that leads nowhere, or to a conversation the viewer doesn't
// have, opens on Teams web.
func TestMeetingCode(t *testing.T) {
	b, page, _ := serveRemoteAs(t, true)
	var mu sync.Mutex
	var asked []map[string]any
	left := 0
	thread := "19:meeting_plan@thread.v2"
	page.mu.Lock()
	page.hook = func(method, u, body string, _ bool) (int, string) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case method == "POST" && u == callService:
			var o map[string]any
			_ = json.Unmarshal([]byte(body), &o)
			asked = append(asked, o)
			return 200, `{"links":{"leave":"` + mixerAt + `leave"},"activeModalities":{"groupChat":{"threadId":"` + thread + `","messageId":"0"}},"meetingInfo":{"tenantId":"t-1","organizerId":"o-1"}}`
		case u == mixerAt+"leave":
			left++
			return 200, `{}`
		}
		return 0, ""
	}
	page.mu.Unlock()
	opened, started := make(chan string, 4), make(chan string, 4)
	b.OpenCall = func(u string) { opened <- u }
	b.StartCall = func(ch string, _ func()) { started <- ch }
	b.rung(`{"channel":"endpoint","endpointId":"e1","trouterUri":"https://x.trouter.teams.microsoft.com:3443/v4/f/abc//unifiedPresenceService"}`)
	b.umu.Lock()
	b.byConv[thread], b.joins["GMEETING"] = "GMEETING", planJoin
	b.umu.Unlock()
	next := func(what string, c chan string) string {
		t.Helper()
		select {
		case s := <-c:
			return s
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: nothing came", what)
			return ""
		}
	}
	b.LinkIn(codeJoin)
	if u := next("not chosen", opened); u != codeJoin {
		t.Errorf("opened %q", u)
	}
	mu.Lock()
	if len(asked) != 0 {
		t.Error("Teams was asked though meetings open on the web")
	}
	mu.Unlock()
	b.SetMeetingsHere(true)
	for range 2 {
		b.LinkIn(codeJoin)
		if ch := next("chosen", started); ch != "GMEETING" {
			t.Errorf("started %q", ch)
		}
	}
	mu.Lock()
	if len(asked) != 1 || left != 1 {
		t.Fatalf("asked %d times, left %d", len(asked), left)
	}
	raw, _ := json.Marshal([]any{asked[0]["meetingData"], asked[0]["callInvitation"], asked[0]["conversationRequest"].(map[string]any)["suppressDialout"]})
	if want := `[{"meetingCode":"234567890123","meetingUrl":"` + codeJoin + `","passcode":"pw"},null,true]`; string(raw) != want {
		t.Errorf("asked\n%s\nwant\n%s", raw, want)
	}
	thread = "19:meeting_other@thread.v2"
	mu.Unlock()
	for _, u := range []string{codeJoin + "1", codeJoin + "2"} {
		b.LinkIn(u)
		if got := next("unknown here", opened); got != u {
			t.Errorf("opened %q", got)
		}
		mu.Lock()
		thread = "" // the next one leads nowhere
		mu.Unlock()
	}
}
