package teams

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/huddle"
)

// A computer with many networks still says its relays, which are the ways that
// work from anywhere, and they come last.
func TestChosenAddresses(t *testing.T) {
	var all []string
	for i := range 20 {
		all = append(all, fmt.Sprintf("1 1 UDP %d 192.0.2.%d 1 typ host", 99-i, i))
	}
	for _, k := range []string{"srflx", "relay", "relay"} {
		all = append(all, "1 1 UDP 1 198.51.100.1 1 typ "+k+" raddr 0.0.0.0 rport 0")
	}
	got := chosen(all)
	if len(got) != mostCandidates || !slices.Equal(got[:9], all[:9]) || !slices.Equal(got[9:], all[20:]) {
		t.Errorf("%d chosen: %s", len(got), strings.Join(got, "\n"))
	}
	if few := all[18:]; !slices.Equal(chosen(few), few) {
		t.Errorf("of few, only %v", chosen(few))
	}
}

// What the viewer changes doesn't wait for an offer that only says our
// addresses again, and that one's answer isn't taken for the next one's.
func TestAddressesGiveWay(t *testing.T) {
	b, _, _ := serveRemoteAs(t, true)
	l := b.newLine("D1")
	minor, camera := make(chan error, 1), make(chan error, 1)
	next := func() callEvent {
		select {
		case e := <-l.events:
			return e
		case <-time.After(5 * time.Second):
			t.Fatal("nothing is offered")
			panic("")
		}
	}
	tag := func(o obj) string {
		return strings.Split(strings.SplitN(o["mediaAnswer"].(string), l.id+"/", 2)[1], "/")[0]
	}
	go func() { minor <- l.sayAgain() }()
	next()
	l.begun()
	first := callEvent{tag: tag(l.offers())}
	if err := l.sayAgain(); !errors.Is(err, huddle.ErrCrossed) {
		t.Errorf("twice at once: %v", err)
	}
	go func() { camera <- l.Renegotiate() }()
	next()
	if l.settled() != nil {
		t.Error("what became of the addresses' offer is taken for the camera's")
	}
	l.begun()
	if err := <-minor; !errors.Is(err, huddle.ErrCrossed) {
		t.Errorf("the addresses' offer ended with %v", err)
	}
	second := callEvent{tag: tag(l.offers())}
	if !l.stale(first) || l.stale(second) || l.stale(callEvent{tag: "theirs"}) {
		t.Error("which answer is whose got mixed up")
	}
	l.settled() <- nil
	if err := <-camera; err != nil {
		t.Errorf("the camera: %v", err)
	}
}

// A hang-up that didn't get through is said another way: the other side isn't
// left with a call that is over.
func TestHangupTwice(t *testing.T) {
	for _, c := range []struct {
		status int
		want   []string
	}{{200, []string{"POST leave"}}, {404, []string{"POST leave", "DELETE leg"}}} {
		b, page, _ := serveRemoteAs(t, true)
		var asked []string
		page.mu.Lock()
		page.hook = func(method, u, _ string, _ bool) (int, string) {
			if name, ok := strings.CutPrefix(u, personAt); ok {
				asked = append(asked, method+" "+name)
				if name == "leave" {
					return c.status, "{}"
				}
				return 200, "{}"
			}
			return 0, ""
		}
		page.mu.Unlock()
		l := b.newLine("D1")
		l.keep(map[string]any{"leave": personAt + "leave", "callLeg": personAt + "leg"})
		l.hangup(context.Background(), true)
		page.mu.Lock()
		if !slices.Equal(asked, c.want) {
			t.Errorf("after %d: %v, not %v", c.status, asked, c.want)
		}
		page.mu.Unlock()
	}
}

func TestAnsweredBy(t *testing.T) {
	sdp := func(u string) string {
		return "v=0\r\nm=audio 9 RTP/SAVP 111\r\na=ice-ufrag:" + u + "\r\na=fingerprint:sha-256 AA\r\na=setup:active\r\n"
	}
	early := map[string]bool{whose(sdp("a")): true, whose(sdp("b")): true}
	if got := answeredBy(sdp("b"), early); got != "2 aparelhos responderam antes, quem atendeu é o mesmo; setup active" {
		t.Error(got)
	}
	if got := answeredBy(sdp("c"), early); !strings.Contains(got, "é novo") {
		t.Error(got)
	}
}
