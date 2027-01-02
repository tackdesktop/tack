package teams

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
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

// liveHuddle is a huddle as the window asks for them.
type liveHuddle struct {
	By    string   `json:"created_by"`
	In    []string `json:"participants"`
	Ended bool     `json:"has_ended"`
	Start int64    `json:"date_start"`
}

func huddlesShown(t *testing.T, b *Bridge) []liveHuddle {
	t.Helper()
	res, err := http.Post(b.Session().FS.URL+"api/edge/T/huddles/list", "application/json", strings.NewReader(`{"token":"`+b.Session().Creds().Token+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var l struct{ Huddles []liveHuddle }
	_ = json.NewDecoder(res.Body).Decode(&l)
	return l.Huddles
}

func TestUnderwayIn(t *testing.T) {
	now := time.Now()
	in := func(k, v string) *underway {
		raw, _ := json.Marshal(v)
		all := underwayIn(map[string]json.RawMessage{"topic": []byte(`"x"`), k: raw}, now)
		if len(all) == 0 {
			return nil
		}
		return &all[0]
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
	type room = liveHuddle
	running := func() []room { return huddlesShown(t, b) }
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
	b.left(g, nil, true)
	eventually(t, "its line goes on", ended)
	if _, on := b.underway(g); on {
		t.Error("it is still there")
	}
}

// The app opens with the list it kept, Teams confirms it, and somebody the directory
// doesn't name is in a huddle: who they are is asked once there is somebody to ask.
func TestStartWithAHuddle(t *testing.T) {
	b, p, _ := serveRemoteAs(t, true)
	path := filepath.Join(t.TempDir(), "list.json")
	b.snapPath = path
	b.snap()
	again := Resume(path, &Browser{}, true)
	if again == nil {
		t.Fatal("nothing was kept")
	}
	again.remote.page, again.WithAgent = p, true
	ln, err := Listen()
	if err != nil {
		t.Fatal(err)
	}
	if err := again.Serve(ln); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(again.Close)
	tn := Tenant{Name: b.tenant.Name, Domain: b.tenant.Domain, Self: b.tenant.Self, Chats: b.tenant.Chats, Teams: b.tenant.Teams, Users: b.tenant.Users,
		Huddles: map[string]underway{"19:m@thread.v2": {at: huddleAt, call: "c", by: "8:orgid:fora", kind: "groupCall", until: time.Now().Add(time.Hour)}}}
	done := make(chan struct{})
	go func() { again.catchUp(tn); close(again.remote.gate); close(done) }() // as Arrive does
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the app waits for itself")
	}
	if got := huddlesShown(t, again); len(got) != 1 {
		t.Errorf("shown: %+v", got)
	}
}

// The computer sleeps through the end of a huddle: the clock goes on, and the timers
// don't. Until Teams is asked, going in goes to where it was, and calls nobody.
func TestHuddleOthersEndWhileAsleep(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	const conv = "19:m@thread.v2"
	g := b.byConv[conv]
	p.set("conversations/"+conv+"?view=", `{"threadProperties":{}}`)
	b.huddleIs(g, &underway{at: huddleAt, call: "c1", by: "8:orgid:ana", kind: "groupCall", until: time.Now().Add(time.Hour)}, false)
	b.underways.mu.Lock()
	u := b.underways.of[g]
	u.until = time.Now().Add(-time.Minute)
	b.underways.of[g] = u
	b.underways.mu.Unlock()
	b.rung(`{"channel":"endpoint","endpointId":"e1","trouterUri":"https://x.trouter.teams.microsoft.com:3443/v4/f/abc//unifiedPresenceService"}`)
	if r := call("rooms.join", "channel_id", g); r["ok"] != true || r["room"].(map[string]any)["last_invite_status_by_user"] != nil {
		t.Errorf("going in calls people: %v", r)
	}
	if l := b.Line(g).(*line); l.into != huddleAt {
		t.Errorf("the line goes to %q", l.into)
	}
	b.Woke()
	eventually(t, "awake, it is still there", func() bool { return len(huddlesShown(t, b)) == 0 })
	if _, on := b.underway(g); on {
		t.Error("it goes on")
	}
	if b.Line(g).(*line).into != "" {
		t.Error("a new huddle goes into the one that is over")
	}
}

// A note says that it is over, and the conversation has it for a while still: it doesn't
// come back, and isn't told of twice. One that is renewed later goes on.
func TestHuddleEndedAndStillSaid(t *testing.T) {
	b, p, _ := serveRemoteAs(t, true)
	const conv = "19:t@thread.tacv2"
	ch, until := b.byConv[conv], time.Now().Add(time.Hour)
	is := func(until time.Time) {
		raw, _ := json.Marshal(obj{"threadProperties": obj{liveState + ":17": stateOf("c1", "8:orgid:ana", "adHocMeeting", huddleAt, until)}})
		p.set("conversations/"+conv+"?view=", string(raw))
	}
	is(until)
	if n := timesPushed(t, b, "huddle_recommend", func() {
		b.readUnderway(conv, true)
		ms := time.Now().UnixMilli() + 1
		b.noteEnded(Message{ID: fmt.Sprint(ms), From: "8:orgid:ana", ConversationLink: "https://x/conversations/" + conv + ";messageid=99"})
		time.Sleep(100 * time.Millisecond)
		if _, on := b.underway(ch); !on {
			t.Error("the end of another, in another post, ended it")
		}
		b.noteEnded(Message{ID: fmt.Sprint(ms), From: "8:orgid:ana", ConversationLink: "https://x/conversations/" + conv + ";messageid=17"})
		eventually(t, "it goes on", func() bool { _, on := b.underway(ch); return !on })
		b.readUnderway(conv, true)
		if _, on := b.underway(ch); on || len(huddlesShown(t, b)) > 0 {
			t.Error("it came back")
		}
	}); n != 1 {
		t.Errorf("told %d times", n)
	}
	b.underways.about("c1", func(c *pastCall) { c.ended = time.Now().Add(-2 * time.Minute) })
	is(until.Add(time.Hour))
	b.readUnderway(conv, true)
	if _, on := b.underway(ch); !on {
		t.Error("one that goes on after its end isn't there")
	}
}

// Two in one channel, each in its post and renewed in its turn: one of them shows, each is
// told of once at most, and the other takes its place when it ends.
func TestTwoHuddlesInAChannel(t *testing.T) {
	b, p, _ := serveRemoteAs(t, true)
	const conv = "19:t@thread.tacv2"
	ch, soon := b.byConv[conv], time.Now().Add(time.Hour)
	is := func(posts map[string]time.Time) {
		props := obj{}
		for post, until := range posts {
			props[liveState+":"+post] = stateOf("c"+post, "8:orgid:ana", "adHocMeeting", huddleAt, until)
		}
		raw, _ := json.Marshal(obj{"threadProperties": props})
		p.set("conversations/"+conv+"?view=", string(raw))
	}
	if n := timesPushed(t, b, "huddle_recommend", func() {
		for i := range 6 {
			is(map[string]time.Time{"17": soon.Add(time.Duration(i%2) * time.Minute), "18": soon.Add(time.Duration(1-i%2) * time.Minute)})
			b.readUnderway(conv, true)
		}
	}); n != 1 {
		t.Errorf("told %d times of the same", n)
	}
	first, _ := b.underway(ch)
	other := map[string]string{"c17": "18", "c18": "17"}[first.call]
	is(map[string]time.Time{other: soon})
	b.readUnderway(conv, true)
	if now, on := b.underway(ch); !on || now.call != "c"+other || len(huddlesShown(t, b)) != 1 {
		t.Errorf("the other one: %+v %v", now, on)
	}
}

// The viewer began it, leaves and the others stay: it has who was there as they left, and
// not themselves, which would be another device of theirs.
func TestHuddleTheViewerBeganAndLeft(t *testing.T) {
	b, p, _ := serveRemoteAs(t, true)
	const conv = "19:m@thread.v2"
	g, ana := b.byConv[conv], b.userID("8:orgid:ana")
	raw, _ := json.Marshal(obj{"threadProperties": obj{liveState: stateOf("c1", b.tenant.Self, "groupCall", huddleAt, time.Now().Add(time.Hour))}})
	p.set("conversations/"+conv+"?view=", string(raw))
	b.readUnderway(conv, true)
	if got := huddlesShown(t, b); len(got) != 1 || !slices.Equal(got[0].In, []string{demo.SelfID}) {
		t.Errorf("on another device of theirs: %+v", got)
	}
	b.left(g, []string{ana}, true)
	eventually(t, "it isn't there any more", func() bool { got := huddlesShown(t, b); return len(got) == 1 && slices.Equal(got[0].In, []string{ana}) })
}

// The viewer left it with somebody there, and a second try of theirs comes to nothing.
func TestHuddleSecondTryComesToNothing(t *testing.T) {
	b, p, _ := serveRemoteAs(t, true)
	const conv = "19:m@thread.v2"
	g, ana := b.byConv[conv], b.userID("8:orgid:ana")
	raw, _ := json.Marshal(obj{"threadProperties": obj{liveState: stateOf("c1", b.tenant.Self, "groupCall", huddleAt, time.Now().Add(time.Hour))}})
	p.set("conversations/"+conv+"?view=", string(raw))
	b.readUnderway(conv, true)
	b.left(g, []string{ana}, true)
	there, been := (&line{b: b, ch: g, goes: "c1"}).around()
	if b.left(g, there, been); been {
		t.Error("they were in it")
	}
	eventually(t, "nobody is in it now", func() bool { got := huddlesShown(t, b); return len(got) == 1 && slices.Equal(got[0].In, []string{ana}) })
}

// Awake with no network for longer than the tries, a huddle that goes on all the while is
// there again once there is one.
func TestHuddleOnWithNoNetwork(t *testing.T) {
	b, p, _ := serveRemoteAs(t, true)
	const conv = "19:m@thread.v2"
	g := b.byConv[conv]
	raw, _ := json.Marshal(obj{"threadProperties": obj{liveState: stateOf("c1", "8:orgid:ana", "groupCall", huddleAt, time.Now().Add(2*time.Hour))}})
	p.set("conversations/"+conv+"?view=", string(raw))
	b.huddleIs(g, &underway{at: huddleAt, call: "c1", by: "8:orgid:ana", kind: "groupCall", until: time.Now().Add(time.Hour)}, false)
	var off atomic.Bool
	off.Store(true)
	p.mu.Lock()
	p.hook = func(method, u, body string, x bool) (int, string) {
		if off.Load() && strings.Contains(u, conv+"?view=") {
			return 503, "{}"
		}
		return 0, ""
	}
	p.mu.Unlock()
	if b.readUnderway(conv, false) {
		t.Error("with no answer there is nothing more to ask, before its time is over")
	}
	b.underways.mu.Lock()
	u := b.underways.of[g]
	u.until = time.Now().Add(-time.Minute)
	b.underways.of[g] = u
	b.underways.mu.Unlock()
	if b.readUnderway(conv, false) {
		t.Error("nor after")
	}
	if b.readUnderway(conv, true); len(huddlesShown(t, b)) != 0 {
		t.Error("its time is over, nobody says that it goes on, and it is there")
	}
	off.Store(false)
	b.Reconnected()
	eventually(t, "the network is back and it isn't", func() bool { return len(huddlesShown(t, b)) == 1 })
	b.underways.mu.Lock()
	defer b.underways.mu.Unlock()
	if len(b.underways.lost) != 0 {
		t.Errorf("still to be asked about: %v", b.underways.lost)
	}
}

// What seemed its end wasn't, and it is renewed right after.
func TestHuddleRenewedAfterItsEnd(t *testing.T) {
	b, p, _ := serveRemoteAs(t, true)
	const conv = "19:t@thread.tacv2"
	ch, until := b.byConv[conv], time.Now().Add(time.Hour)
	set := func(until time.Time) {
		raw, _ := json.Marshal(obj{"threadProperties": obj{liveState + ":17": stateOf("c1", "8:orgid:ana", "adHocMeeting", huddleAt, until)}})
		p.set("conversations/"+conv+"?view=", string(raw))
	}
	set(until)
	b.readUnderway(conv, true)
	b.huddleOver(ch, "c1")
	set(until.Add(10 * time.Minute))
	b.underways.about("c1", func(c *pastCall) { c.ended = time.Now().Add(2*time.Second - endedFor) })
	if b.readUnderway(conv, true); len(huddlesShown(t, b)) != 0 {
		t.Error("its end isn't believed")
	}
	eventually(t, "nobody looked again", func() bool { return len(huddlesShown(t, b)) == 1 })
}

// The app opens with it going on for a while, and its note is loaded after.
func TestHuddleSince(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	const conv = "19:m@thread.v2"
	g, began := b.byConv[conv], time.Now().Add(-40*time.Minute)
	raw, _ := json.Marshal(obj{"threadProperties": obj{liveState: stateOf("c1", "8:orgid:ana", "groupCall", huddleAt, time.Now().Add(time.Hour))}})
	p.set("conversations/"+conv+"?view=", string(raw))
	p.set("conversations/"+conv+"/messages?", fmt.Sprintf(`{"messages":[{"id":"%d","from":"https://x/contacts/8:orgid:ana","messagetype":"Event/Call","content":"<partlist alt=\"\"></partlist>","conversationLink":"https://x/conversations/%s"}]}`, began.UnixMilli(), conv))
	b.huddleIs(g, &underway{at: huddleAt, call: "c1", by: "8:orgid:ana", kind: "groupCall", until: time.Now().Add(time.Hour)}, false)
	said := func() (at []int64) {
		for _, x := range call("conversations.history", "channel", g)["messages"].([]any) {
			if room, _ := x.(map[string]any)["room"].(map[string]any); room != nil {
				at = append(at, int64(room["date_start"].(float64)))
			}
		}
		return at
	}
	eventually(t, "it began as the app opened", func() bool { return slices.Equal(said(), []int64{began.Unix()}) })
}

// It ends between the viewer's asking to go in and the line that takes them there.
func TestHuddleEndsOnTheWayIn(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	g := b.byConv["19:m@thread.v2"]
	p.set("conversations/19:m@thread.v2?view=", `{"threadProperties":{}}`)
	b.huddleIs(g, &underway{at: huddleAt, call: "c1", by: "8:orgid:ana", kind: "groupCall", until: time.Now().Add(time.Hour)}, false)
	b.rung(`{"channel":"endpoint","endpointId":"e1","trouterUri":"https://x.trouter.teams.microsoft.com:3443/v4/f/abc//unifiedPresenceService"}`)
	call("rooms.join", "channel_id", g)
	b.huddleIs(g, nil, true)
	if l := b.Line(g).(*line); l.into != huddleAt {
		t.Errorf("the line goes to %q", l.into)
	}
	if l := b.Line(g).(*line); l.into != "" {
		t.Error("and so does the next one, which is a new huddle")
	}
}

// Who began it takes long to have a name, and by then it is over.
func TestHuddleOverBeforeItShows(t *testing.T) {
	b, p, _ := serveRemoteAs(t, true)
	g := b.byConv["19:m@thread.v2"]
	asked, go_ := make(chan bool, 4), make(chan bool)
	p.mu.Lock()
	p.hook = func(method, u, body string, x bool) (int, string) {
		if strings.Contains(body, "8:orgid:nova") || strings.Contains(u, "8:orgid:nova") {
			asked <- true
			<-go_
		}
		return 0, ""
	}
	p.mu.Unlock()
	done := make(chan bool)
	go func() {
		b.huddleIs(g, &underway{at: huddleAt, call: "c1", by: "8:orgid:nova", kind: "groupCall", until: time.Now().Add(time.Hour)}, true)
		close(done)
	}()
	select {
	case <-asked:
	case <-time.After(5 * time.Second):
		t.Fatal("nobody asked who it is")
	}
	over := make(chan bool)
	go func() { b.huddleIs(g, nil, true); close(over) }()
	eventually(t, "it goes on", func() bool { _, on := b.underway(g); return !on })
	close(go_)
	<-done
	<-over
	if got := huddlesShown(t, b); len(got) != 0 {
		t.Errorf("it shows, and it is over: %+v", got)
	}
}
