package teams

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/huddle"
)

const huddleAt = "https://api.flightproxy.teams.microsoft.com/api/v2/ep/conv-br-01.conv.skype.com/conv/abc?i=1&e=2"

// stateOf is what Teams keeps in a conversation about a huddle.
func stateOf(call, by, kind, at string, until time.Time) string {
	raw, _ := json.Marshal(obj{"conversationUrl": at, "conversationId": call, "groupCallInitiator": by, "expiration": until.Unix(), "status": "Active",
		"conversationType": kind, "meetingInfo": obj{"tenantId": "t1", "organizerId": "o1"}})
	return string(raw)
}

func TestUnderwayIn(t *testing.T) {
	now := time.Now()
	in := func(k, v string) *underway {
		raw, _ := json.Marshal(v)
		return underwayIn(map[string]json.RawMessage{"topic": []byte(`"x"`), k: raw}, now)
	}
	soon := now.Add(time.Hour)
	if u := in(liveState, stateOf("c1", "8:orgid:ana", "groupCall", huddleAt, soon)); u == nil || u.at != huddleAt || u.by != "8:orgid:ana" || u.meets() || u.link("19:x@thread.v2") != "" {
		t.Errorf("a group's: %+v", u)
	}
	u := in(liveState+":1700000004000", stateOf("c1", "8:orgid:ana", "adHocMeeting", huddleAt, soon))
	if u == nil || u.message != "1700000004000" || !u.meets() {
		t.Fatalf("a channel's: %+v", u)
	}
	if m, ok := meetingOf(u.link("19:x@thread.tacv2")); !ok || m.thread != "19:x@thread.tacv2" || m.message != "1700000004000" || m.tenant != "t1" || m.organizer != "o1" {
		t.Errorf("it opens at %q: %+v", u.link("19:x@thread.tacv2"), m)
	}
	if u := in(liveState, stateOf("c1", "8:orgid:ana", "groupCall", huddleAt, now.Add(-time.Minute))); u != nil {
		t.Errorf("one that is over: %+v", u)
	}
	if u := in(liveState, stateOf("c1", "8:orgid:ana", "groupCall", "https://evil.example/conv", soon)); u == nil || u.at != "" {
		t.Errorf("an address that isn't Teams': %+v", u)
	}
	for _, no := range []string{"", "{}", "null", "[]", `{"expiration":"x"}`} {
		if u := in(liveState, no); u != nil {
			t.Errorf("%q: %+v", no, u)
		}
	}
	var r rawUnderway // as the list of conversations has it
	_ = json.Unmarshal([]byte(`{"conversationUrl":"`+huddleAt+`","conversationId":"c","groupCallInitiator":"8:orgid:ana","expiration":"`+soon.UTC().Format(time.RFC3339)+`","tenantId":"t","organizerId":"o","conversationType":"scheduledMeeting"}`), &r)
	if u, on := r.read(now); !on || u.tenant != "t" || u.until.Sub(soon).Abs() > time.Second {
		t.Errorf("the list's: %+v %v", u, on)
	}
}

// A huddle the others are in shows in the group with who began it, is entered where it
// is, and is over when they leave.
func TestHuddleOthersAreIn(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	const conv = "19:m@thread.v2"
	g, ana := b.byConv[conv], b.userID("8:orgid:ana")
	props := "conversations/" + conv + "?view="
	began := time.Now().Add(-time.Minute).UnixMilli()
	note := func(at int64, content string) rawMessage {
		return rawMessage{ID: strconv.FormatInt(at, 10), From: "https://x/contacts/8:orgid:ana", MessageType: "Event/Call", Content: content, ConversationLink: "https://x/conversations/" + conv}
	}
	is := func(state string) {
		if state == "" {
			p.set(props, `{"threadProperties":{"topic":"x"}}`)
			return
		}
		raw, _ := json.Marshal(obj{"threadProperties": obj{liveState: state}})
		p.set(props, string(raw))
	}
	type room struct {
		By    string   `json:"created_by"`
		In    []string `json:"participants"`
		Ended bool     `json:"has_ended"`
		Start int64    `json:"date_start"`
	}
	running := func() (rooms []room) {
		res, err := http.Post(b.Session().FS.URL+"api/edge/T/huddles/list", "application/json", strings.NewReader(`{"token":"`+b.Session().Creds().Token+`"}`))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var l struct{ Huddles []room }
		_ = json.NewDecoder(res.Body).Decode(&l)
		return l.Huddles
	}
	row := func() (r room, subtype string) {
		ts, _ := slackTS(strconv.FormatInt(began, 10))
		for _, x := range call("conversations.history", "channel", g)["messages"].([]any) {
			if m := x.(map[string]any); m["ts"] == ts {
				raw, _ := json.Marshal(m["room"])
				_ = json.Unmarshal(raw, &r)
				subtype, _ = m["subtype"].(string)
			}
		}
		return
	}
	p.set("conversations/"+conv+"/messages?", `{"messages":[{"id":"1700000000000","from":"https://x/contacts/8:orgid:ana","messagetype":"Text","content":"oi","conversationLink":"https://x/conversations/`+conv+`"}]}`)
	call("conversations.history", "channel", g)

	is(stateOf("c1", "8:orgid:ana", "groupCall", huddleAt, time.Now().Add(time.Hour)))
	if n := timesPushed(t, b, "sh_room_join", func() {
		if err := b.sync(g, []rawMessage{note(began, `<partlist alt=""></partlist>`)}); err != nil {
			t.Fatal(err)
		}
		eventually(t, "nothing says there is a huddle", func() bool { _, on := b.underway(g); return on && len(running()) == 1 })
	}); n != 1 {
		t.Errorf("the window was told %d times", n)
	}
	if r := running()[0]; r.By != ana || !slices.Equal(r.In, []string{ana}) || r.Ended || r.Start != began/1000 {
		t.Errorf("the huddle: %+v", r)
	}
	eventually(t, "the line in the group isn't the huddle's", func() bool { r, kind := row(); return kind == huddleThread && !r.Ended && len(r.In) == 1 })
	b.rung(`{"channel":"endpoint","endpointId":"e1","trouterUri":"https://x.trouter.teams.microsoft.com:3443/v4/f/abc//unifiedPresenceService"}`)
	if r := call("rooms.join", "channel_id", g); r["ok"] != true || r["room"].(map[string]any)["last_invite_status_by_user"] != nil {
		t.Errorf("entering it calls people: %v", r)
	}

	// into it: where it is, and nobody is called
	m := &groupMixer{t: t, b: b, refuse: map[int]int{}, sound: true}
	entered := make(chan string, 2)
	p.mu.Lock()
	p.hook = func(method, u, body string, x bool) (int, string) {
		if method == "POST" && u == callService {
			t.Error("it called the group again")
		}
		if u == huddleAt {
			entered <- body
			return m.hook(method, callService, body, x)
		}
		return m.hook(method, u, body, x)
	}
	p.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, err := huddle.Join(ctx, huddle.Options{Client: roomCaller{}, SelfID: demo.SelfID, Device: huddle.NewToneDevice(440),
		Line: func(string) huddle.Line { return b.Line(g) }, Logf: t.Logf}, g)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Participants map[string]json.RawMessage
		GroupChat    struct{ ThreadID string }
		Request      struct{ SuppressDialout bool } `json:"conversationRequest"`
	}
	select {
	case raw := <-entered:
		_ = json.Unmarshal([]byte(raw), &body)
	case <-time.After(15 * time.Second):
		t.Fatal("it didn't go where the huddle is")
	}
	if body.Participants["to"] != nil || body.GroupChat.ThreadID != conv || !body.Request.SuppressDialout {
		t.Errorf("what was asked: %+v", body)
	}
	s.Leave()
	eventually(t, "the others stayed, and it isn't there", func() bool { _, on := b.underway(g); return on && !b.lineIn(g) && len(running()) == 1 })

	// over
	is("")
	if n := timesPushed(t, b, "sh_room_leave", func() {
		b.pushed(fmt.Sprintf(`{"channel":"event","eventKind":"thread_update","conversationId":%q}`, conv))
		eventually(t, "it is still there", func() bool { return len(running()) == 0 })
	}); n != 1 {
		t.Errorf("the window was told %d times that it is over", n)
	}
	eventually(t, "its line says it goes on", func() bool { r, _ := row(); return r.Ended })
}

// One that is over by the time the viewer enters says so, and calls nobody.
func TestHuddleJustOver(t *testing.T) {
	b, p, _ := serveRemoteAs(t, true)
	g := b.byConv["19:m@thread.v2"]
	b.huddleIs(g, &underway{at: huddleAt, call: "c1", by: "8:orgid:ana", kind: "groupCall", until: time.Now().Add(time.Hour)}, false)
	m := &groupMixer{t: t, b: b, refuse: map[int]int{}, sound: true}
	p.mu.Lock()
	p.hook = func(method, u, body string, x bool) (int, string) {
		if u == huddleAt {
			return 404, `{}`
		}
		if u == callService {
			t.Error("it called the group")
		}
		return m.hook(method, u, body, x)
	}
	p.mu.Unlock()
	b.rung(`{"channel":"endpoint","endpointId":"e1","trouterUri":"https://x.trouter.teams.microsoft.com:3443/v4/f/abc//unifiedPresenceService"}`)
	s, err := huddle.Join(t.Context(), huddle.Options{Client: roomCaller{}, SelfID: demo.SelfID, Device: huddle.NewToneDevice(440),
		Line: func(string) huddle.Line { return b.Line(g) }, Logf: t.Logf}, g)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Leave()
	eventually(t, "it goes on trying", func() bool { return s.State().Phase == huddle.Ended })
	if err := s.State().Err; err == nil || !strings.Contains(fmt.Sprint(err), "não foi completado") && !strings.Contains(fmt.Sprint(err), "complete") {
		t.Errorf("it ends with %v", err)
	}
	if _, on := b.underway(g); on {
		t.Error("it is still there")
	}
}

// A huddle that begins in a channel rings nobody: the viewer is told, unless they turned
// that off, began it themselves or it began long ago.
func TestNewHuddleInAChannel(t *testing.T) {
	b, _, call := serveRemoteAs(t, true)
	ch := b.byConv["19:t@thread.tacv2"]
	n := 0
	kind := "adHocMeeting"
	begins := func(by string, ago time.Duration) int {
		n++
		u := &underway{at: huddleAt, call: fmt.Sprint("c", n), by: by, kind: kind, until: time.Now().Add(time.Hour)}
		b.underways.mu.Lock()
		if b.underways.notes == nil {
			b.underways.notes = map[string]huddleNote{}
		}
		b.underways.notes[ch] = huddleNote{at: time.Now().Add(-ago)}
		b.underways.mu.Unlock()
		defer b.huddleIs(ch, nil, true)
		return timesPushed(t, b, "huddle_recommend", func() { b.huddleIs(ch, u, true) })
	}
	if got := begins("8:orgid:ana", 0); got != 1 {
		t.Errorf("told %d times", got)
	}
	if got := begins(b.tenant.Self, 0); got != 0 {
		t.Error("told of their own")
	}
	if got := begins("8:orgid:ana", time.Hour); got != 0 {
		t.Error("told of an old one")
	}
	kind = "scheduledMeeting"
	if got := begins("8:orgid:ana", 0); got != 0 {
		t.Error("told of a planned meeting, which has its reminder")
	}
	kind = "adHocMeeting"
	call("users.prefs.set", "name", smartNotify, "value", "false")
	if got := begins("8:orgid:ana", 0); got != 0 {
		t.Error("told with the notices off")
	}
	// it opens in Teams web where meetings aren't in the app
	b.huddleIs(ch, &underway{at: huddleAt, call: "c9", by: "8:orgid:ana", kind: "adHocMeeting", message: "17", tenant: "t", organizer: "o", until: time.Now().Add(time.Hour)}, false)
	opened := make(chan string, 1)
	b.OpenCall = func(u string) { opened <- u }
	if r := call("rooms.join", "channel_id", ch); r["ok"] == true {
		t.Errorf("a channel's meeting opened here: %v", r)
	}
	if u := <-opened; !strings.HasPrefix(u, "https://teams.microsoft.com/l/meetup-join/19") {
		t.Errorf("opened %q", u)
	}
}

// The viewer leaves and the huddle is over before Teams is asked again: nothing goes on
// saying that it is there.
func TestHuddleOverAsTheViewerLeaves(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	const conv = "19:m@thread.v2"
	g := b.byConv[conv]
	began := strconv.FormatInt(time.Now().Add(-time.Minute).UnixMilli(), 10)
	p.set("conversations/"+conv+"/messages?", `{"messages":[{"id":"`+began+`","from":"https://x/contacts/8:orgid:ana","messagetype":"Event/Call","content":"<partlist alt=\"\"></partlist>","conversationLink":"https://x/conversations/`+conv+`"}]}`)
	p.set("conversations/"+conv+"?view=", `{"threadProperties":{}}`)
	b.huddleIs(g, &underway{at: huddleAt, call: "c1", by: "8:orgid:ana", kind: "groupCall", until: time.Now().Add(time.Hour)}, false)
	ended := func() bool {
		ms := call("conversations.history", "channel", g)["messages"].([]any)
		room, _ := ms[0].(map[string]any)["room"].(map[string]any)
		return room != nil && room["has_ended"] == true
	}
	if ended() {
		t.Fatal("its line says that it is over")
	}
	b.left(g)
	eventually(t, "its line goes on", ended)
	if _, on := b.underway(g); on {
		t.Error("it is still there")
	}
}
