package teams

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/huddle"
)

// Someone calls: what takes time is asked for while it rings, and once it is
// picked up each side hears the other.
func TestHuddleReceived(t *testing.T) {
	t.Parallel()
	b, page, _ := serveRemoteAs(t, true)
	p := newCallee(t, b)
	shape := callShape{{mid: "0", kind: "audio", label: labelAudio, ours: true}}
	offer, err := teamsSDP(p.settle(p.pc.CreateOffer(nil)), true, shape, "", false)
	if err != nil {
		t.Fatal(err)
	}
	ours := make(chan string, 1)
	page.mu.Lock()
	page.hook = func(method, u, body string, binary bool) (int, string) {
		switch u {
		case personAt + "attach":
			raw, _ := json.Marshal(obj{"callInvitation": obj{"links": obj{"acceptance": personAt + "accept", "progress": personAt + "progress"},
				"mediaContent": obj{"blob": offer, "fromMixer": false}}})
			return 200, string(raw)
		case personAt + "accept":
			var a struct {
				Is struct {
					Media struct{ Blob string } `json:"mediaContent"`
				} `json:"callAcceptance"`
			}
			_ = json.Unmarshal([]byte(body), &a)
			ours <- a.Is.Media.Blob
			return 200, `{"callAcceptanceAcknowledgement":{"links":{}}}`
		}
		return p.hook(method, u, body, binary)
	}
	page.mu.Unlock()
	b.rung(strings.Replace(socketAt, "%s", "abc", 1))
	b.ring(incoming{ID: "c1", Caller: "8:orgid:ana", Attach: personAt + "attach"})
	dm := b.byConv[chatID]
	relays := func() int { return len(bodies(page, relayTokens)) }
	eventually(t, "no relay is asked for while it rings", func() bool { return relays() == 1 })
	l := b.Line(dm)
	if l == nil {
		t.Fatal("it can't be picked up here")
	}
	card := &ear{stop: make(chan struct{})}
	s, err := huddle.Join(context.Background(), huddle.Options{Client: roomCaller{}, SelfID: demo.SelfID, Device: card, Line: func(string) huddle.Line { return l }, Logf: t.Logf}, dm)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Leave)
	picked := time.Now()
	select {
	case sdp := <-ours:
		if d := time.Since(picked); d > 3*time.Second { // no relay answers here
			t.Errorf("picked up after %v", d)
		}
		plain, err := plainSDP(sdp, shape, true)
		if err == nil {
			err = p.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: plain})
		}
		if err != nil {
			t.Fatalf("our answer: %v\n%s", err, sdp)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("it isn't picked up")
	}
	eventually(t, "not connected", func() bool { return s.State().Phase == huddle.Connected })
	if n := relays(); n != 1 {
		t.Errorf("relays were asked for %d times", n)
	}
	a := &away{t: t, p: p, page: page, s: s, card: card}
	a.heard("picked up")
}
