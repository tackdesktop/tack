package teams

import (
	"encoding/json"
	"strings"
	"testing"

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
