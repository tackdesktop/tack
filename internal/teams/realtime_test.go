package teams

import (
	"context"
	"strings"
	"testing"
	"time"
)

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal(what)
}

func TestPushReadsTheConversation(t *testing.T) {
	b, p, _ := serveRemote(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go b.drain(ctx)
	reads := func() (n int) {
		p.mu.Lock()
		defer p.mu.Unlock()
		for _, a := range p.asked {
			if strings.Contains(a, chatID+"/messages") {
				n++
			}
		}
		return n
	}
	before := reads()
	release := b.hold(chatID)
	for range 5 { // a burst is one read
		b.pushed(`{"channel":"event","eventKind":"new_message","conversationId":"` + chatID + `"}`)
	}
	time.Sleep(200 * time.Millisecond)
	if n := reads(); n != before {
		t.Error("read while the viewer's own message was being stored")
	}
	release()
	eventually(t, "the push was not read", func() bool { return reads() > before })
	time.Sleep(200 * time.Millisecond)
	if n := reads(); n != before+1 {
		t.Errorf("%d reads for one burst", n-before)
	}
}

func TestPushStatusAndPresence(t *testing.T) {
	b, p, _ := serveRemote(t)
	b.pushed(`{"channel":"status","kind":"connected"}`)
	if !b.live.isUp() {
		t.Fatal("not up")
	}
	b.pushed(`{"channel":"endpoint","endpointId":"00000000-0000-4000-8000-000000000000","trouterUri":"https://x.trouter.teams.microsoft.com/v4/f/y/unifiedPresenceService"}`)
	b.subscribe(context.Background())
	p.mu.Lock()
	asked := strings.Join(p.asked, "\n")
	p.mu.Unlock()
	if !strings.Contains(asked, "/v1/pubsub/subscriptions/00000000-0000-4000-8000-000000000000") {
		t.Error("presence wasn't subscribed")
	}
	b.pushed(`{"channel":"status","kind":"disconnected"}`)
	if b.live.isUp() {
		t.Error("still up")
	}
	if b.present() {
		t.Error("a read-only app must not make the viewer look available")
	}
	for _, bad := range []string{``, `null`, `{"channel":"event","eventKind":"typing"}`, `{"channel":"event","eventKind":"new_message"}`} {
		b.pushed(bad)
	}
}

func TestLiveHosts(t *testing.T) {
	r := &Remote{}
	r.setLiveHosts(map[string]any{"calling_trouterUrl": "https://evil.example/v4/c"})
	if r.trouter != "" {
		t.Error("the token would go to another host")
	}
	r.setLiveHosts(map[string]any{"calling_trouterUrl": "https://go-amer.trouter.teams.microsoft.com/v4/c"})
	if r.trouter != "go-amer.trouter.teams.microsoft.com" {
		t.Error(r.trouter)
	}
}
