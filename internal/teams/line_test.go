package teams

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/huddle"
)

func TestCallAddresses(t *testing.T) {
	for raw, want := range map[string]bool{
		callService: true,
		"https://api-amer.flightproxy.teams.microsoft.com/api/v2/ep/x/y":       true,
		"https://api.flightproxy.teams.microsoft.com/other":                    false,
		"https://api.flightproxy.teams.microsoft.com.evil.example/api/v2/ep/x": false,
		"http://api.flightproxy.teams.microsoft.com/api/v2/ep/x":               false,
		"https://cc-brso-01.cc.skype.com/cc/v1/x":                              false,
	} {
		if allowedCall("POST", raw) != want {
			t.Errorf("%s: want %v", raw, want)
		}
	}
	if got := callRoute("https://cc-brso-01.cc.skype.com/cc/v1/x?y=1"); got != "https://api.flightproxy.teams.microsoft.com/api/v2/ep/cc-brso-01.cc.skype.com/cc/v1/x?y=1" {
		t.Error(got)
	}
	if got := callRoute("https://skype.com.evil.example/x"); allowedCall("POST", got) {
		t.Errorf("%s got through", got)
	}
}

func TestJoinAnswersARoom(t *testing.T) {
	b, _, call := serveRemoteAs(t, true)
	dm := b.byConv[chatID]
	opened := make(chan string, 4)
	b.OpenCall = func(u string) { opened <- u }
	if r := call("rooms.join", "channel_id", dm); r["ok"] == true { // the socket isn't up
		t.Fatal(r)
	}
	<-opened
	b.rung(`{"channel":"endpoint","endpointId":"e1","trouterUri":"https://x.trouter.teams.microsoft.com:3443/v4/f/abc//unifiedPresenceService"}`)
	if b.lines.base != "https://x.trouter.teams.microsoft.com:3443/v4/f/abc/" {
		t.Fatal(b.lines.base)
	}
	r := call("rooms.join", "channel_id", dm)
	raw, _ := json.Marshal(r)
	if r["ok"] != true || !strings.Contains(string(raw), huddle.LineScheme+dm) {
		t.Fatalf("%s", raw)
	}
	l := b.Line(dm).(*line)
	if err := l.open(); err != nil {
		t.Fatal(err)
	}
	path := strings.TrimPrefix(l.callback("call", "acceptance"), b.lines.base)
	reply, mine := b.callPush(liveEvent{Channel: "callback", Path: path, Body: "{}"})
	if !mine || !strings.Contains(reply, "mediaRenegotiation") {
		t.Errorf("%q %v", reply, mine)
	}
	if e := <-l.events; e.scope != "call" || e.name != "acceptance" {
		t.Errorf("%+v", e)
	}
	l.close()
	if _, mine := b.callPush(liveEvent{Path: path}); !mine || len(l.events) != 0 {
		t.Error("an ended call still gets events")
	}
	if to, conv := l.others(); len(to) != 1 || conv != chatID || to[0]["id"] == b.tenant.Self {
		t.Errorf("%v %q", to, conv)
	}
}

// A call waits for the calls' socket, and one that Teams can't answer any more
// says so instead of staying mute.
func TestCallNeedsItsSocket(t *testing.T) {
	const at = `{"channel":"endpoint","endpointId":"e%d","trouterUri":"https://x.trouter.teams.microsoft.com:3443/v4/f/%s//unifiedPresenceService"}`
	was := socketBack
	socketBack = 200 * time.Millisecond
	defer func() { socketBack = was }()
	b, _, _ := serveRemoteAs(t, true)
	ctx := context.Background()
	var told *huddle.CallError
	if err := b.lines.wait(ctx); !errors.As(err, &told) {
		t.Errorf("without a socket: %v", err)
	}
	b.rung(fmt.Sprintf(at, 1, "abc"))
	if err := b.lines.wait(ctx); err != nil {
		t.Errorf("with one: %v", err)
	}
	b.rung(`{"channel":"status","kind":"message_loss","detail":"messaging"}`)
	if !b.lines.up() {
		t.Error("a lost message isn't a lost socket")
	}
	b.rung(`{"channel":"status","kind":"disconnected","detail":"closed"}`)
	if b.lines.up() {
		t.Error("up without its socket")
	}
	l := b.newLine("D1")
	if err := l.open(); err != nil {
		t.Fatal(err)
	}
	defer l.close()
	socketBack = 5 * time.Second
	time.AfterFunc(100*time.Millisecond, func() { b.rung(fmt.Sprintf(at, 1, "abc")) })
	if err := b.lines.wait(ctx); err != nil || len(l.events) != 0 {
		t.Errorf("back at the same address: %v, %d events", err, len(l.events))
	}
	b.rung(fmt.Sprintf(at, 2, "def"))
	select {
	case e := <-l.events:
		if e.scope != "own" || e.name != "moved" {
			t.Errorf("%+v", e)
		}
	default:
		t.Error("the call wasn't told of the new address")
	}
	b.Reconnected() // another page: the socket went with the one before
	if b.lines.up() {
		t.Error("up on a page that is gone")
	}
	stop, cancel := context.WithCancel(ctx)
	cancel()
	if err := b.lines.wait(stop); !errors.Is(err, context.Canceled) {
		t.Errorf("hung up while it waited: %v", err)
	}
}
