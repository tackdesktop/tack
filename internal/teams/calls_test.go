package teams

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func ringPayload(evt int, compressed bool) string {
	raw := []byte(`{"callNotification":{"from":{"id":"8:orgid:ana","displayName":"Ana Modelo"},"links":{"attach":"https://x/attach"}},"conversationInvitation":{"isMultiParty":false},"debugContent":{"callId":"c1"}}`)
	push := map[string]any{"evt": evt, "gp": base64.StdEncoding.EncodeToString(raw)}
	if compressed {
		var b bytes.Buffer
		w := zlib.NewWriter(&b)
		_, _ = w.Write(raw)
		w.Close()
		push = map[string]any{"evt": evt, "cp": base64.StdEncoding.EncodeToString(b.Bytes())}
	}
	body, _ := json.Marshal(push)
	p, _ := json.Marshal(map[string]any{"channel": "callback", "path": "", "body": string(body)})
	return string(p)
}

func TestRingOf(t *testing.T) {
	for _, compressed := range []bool{false, true} {
		in, err := ringOf(ringPayload(107, compressed))
		if err != nil || in.ID != "c1" || in.Caller != "8:orgid:ana" || in.Video {
			t.Errorf("%+v %v", in, err)
		}
	}
	if in, err := ringOf(ringPayload(109, false)); err != nil || !in.Video {
		t.Errorf("%+v %v", in, err)
	}
	for _, p := range []string{"", "{}", ringPayload(100, false), `{"channel":"callback","body":"{\"evt\":107,\"cp\":\"AAAA\"}"}`, `{"channel":"status","kind":"connected"}`} {
		if in, err := ringOf(p); err == nil {
			t.Errorf("%q rang: %+v", p, in)
		}
	}
}

func TestAnsweringOpensTheCall(t *testing.T) {
	b, _, call := serveRemote(t)
	var opened []string
	warm := 0
	b.OpenCall = func(u string) { opened = append(opened, u) }
	b.WarmCall = func() { warm++ }
	in, _ := ringOf(ringPayload(107, false))
	b.ring(in)
	b.ring(in) // the same call, from another endpoint
	dm := b.byConv[chatID]
	if warm != 1 || b.ringing.ch != dm {
		t.Fatalf("warm %d, rings in %q, want %q", warm, b.ringing.ch, dm)
	}
	if b.callable(dm) {
		t.Error("a call that couldn't be attached would be answered here")
	}
	b.onCall(dm)
	b.onCall(dm) // a double click
	if len(opened) != 1 || opened[0] != "" || b.ringing.ch != "" {
		t.Errorf("opened %q, still ringing in %q", opened, b.ringing.ch)
	}
	in.ID = "c2"
	b.ring(in)
	if r := call("rooms.inviteResponse", "response", "decline", "channel_id", dm); r["ok"] != true {
		t.Errorf("decline: %v", r)
	}
	eventually(t, "a declined call still rings", func() bool {
		b.ringing.mu.Lock()
		defer b.ringing.mu.Unlock()
		return b.ringing.ch == ""
	})
	if u := b.callURL(dm); !strings.HasPrefix(u, "https://teams.microsoft.com/l/call/0/0?users=") {
		t.Error(u)
	}
}

func TestCallWindowStaysOnTeams(t *testing.T) {
	b := &Browser{}
	for _, u := range []string{"https://example.com/l/meetup-join/x", "http://teams.microsoft.com/l/call/0/0", "javascript:alert(1)"} {
		if err := b.Call(t.Context(), u, false); err == nil {
			t.Errorf("%s was opened", u)
		}
	}
	if u := WebURL("https://teams.microsoft.com/l/call/0/0?users=a"); u != "https://teams.cloud.microsoft/_#/l/call/0/0?users=a" {
		t.Error(u)
	}
}
