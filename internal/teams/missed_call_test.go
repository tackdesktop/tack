package teams

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func callLogged(id, peer, dir, state string, at time.Time) string {
	l, _ := json.Marshal(map[string]any{"callId": id, "callDirection": dir, "callState": state, "startTime": at.UTC().Format(time.RFC3339Nano), "originatorParticipant": map[string]any{"id": peer}})
	p, _ := json.Marshal(string(l)) // JSON inside a string, as Teams has it
	return fmt.Sprintf(`{"id":"1","messagetype":"Text","properties":{"call-log":%s}}`, p)
}

func TestMissedCall(t *testing.T) {
	was := missedWaits
	missedWaits = []time.Duration{time.Millisecond, time.Millisecond}
	defer func() { missedWaits = was }()
	now := time.Now()
	in := incoming{ID: "call-1", Caller: "8:orgid:ana"}
	for name, c := range map[string]struct {
		log  string
		want bool
	}{
		"missed":               {callLogged("CALL-1", "8:orgid:ana", "incoming", "missed", now), true},
		"missed, another id":   {callLogged("x", "8:orgid:ana", "incoming", "missed", now.Add(-3*time.Second)), true},
		"taken elsewhere":      {callLogged("call-1", "8:orgid:ana", "incoming", "accepted", now), false},
		"declined":             {callLogged("call-1", "8:orgid:ana", "incoming", "declined", now), false},
		"an older one":         {callLogged("x", "8:orgid:ana", "incoming", "missed", now.Add(-time.Hour)), false},
		"somebody else's":      {callLogged("x", "8:orgid:bia", "incoming", "missed", now), false},
		"the viewer calling":   {callLogged("x", "8:orgid:ana", "outgoing", "missed", now), false},
		"nothing in the log":   {"", false},
		"not a call log entry": {`{"id":"1","messagetype":"Text"}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			b, p, _ := serveRemote(t)
			p.set("conversations/48:calllogs/messages", `{"messages":[`+c.log+`]}`)
			ch, _ := b.idOf(chatID)
			got := pushed(t, b, "desktop_notification", func() { b.rangOut(ch, in, now) })
			if got != c.want {
				t.Errorf("told of it: %v", got)
			}
		})
	}
}

// pushed reports whether do makes the client get an event of a kind.
func pushed(t *testing.T, b *Bridge, kind string, do func()) bool {
	t.Helper()
	return timesPushed(t, b, kind, do) > 0
}

// timesPushed is how many events of a kind the client gets while do runs.
func timesPushed(t *testing.T, b *Bridge, kind string, do func()) (n int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(b.Session().FS.URL, "http")+"ws/"+b.Session().Creds().Token, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	c.SetReadLimit(1 << 24)
	eventually(t, "no socket", func() bool { return b.Session().FS.Sockets() > 0 })
	do()
	b.sess.World.Push(map[string]any{"type": "the_end"})
	for {
		_, raw, err := c.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var e struct{ Type string }
		_ = json.Unmarshal(raw, &e)
		switch e.Type {
		case kind:
			n++
		case "the_end":
			return n
		}
	}
}
