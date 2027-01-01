package teams

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/demo"
)

// The viewer is told once when somebody they asked about is available: not for busy, nor
// while their own notifications are paused, nor about anybody else.
func TestAwait(t *testing.T) {
	b, _, _ := serveRemote(t)
	b.introduce([]string{ana, bia})
	w, who := b.Session().World, b.userID(ana)
	told := func(mri, state string) bool {
		t.Helper()
		return pushed(t, b, "desktop_notification", func() { b.setPresence(mri, state, false) })
	}
	state := func(can, asked bool) {
		t.Helper()
		if c, a := b.AwaitState(who); c != can || a != asked {
			t.Errorf("it can be asked %v, and was %v", c, a)
		}
	}
	if told(ana, "Available") {
		t.Error("nobody asked")
	}
	state(false, false)
	if told(ana, "InAMeeting") {
		t.Error("nobody asked")
	}
	state(true, false)
	b.Await(who, true)
	state(true, true)
	for _, s := range []string{"Busy", "Away", "AvailableIdle", "DoNotDisturb", "Offline"} {
		if told(ana, s) {
			t.Errorf("told of %s", s)
		}
	}
	if told(bia, "Available") {
		t.Error("told of somebody else")
	}
	w.Stand(false, time.Now().Add(time.Hour))
	if told(ana, "Available") {
		t.Error("told while the viewer has their notifications paused")
	}
	state(true, true)
	w.Stand(false, time.Time{})
	if !told(ana, "Available") {
		t.Error("not told")
	}
	state(false, false)
	if told(ana, "Busy") || told(ana, "Available") {
		t.Error("told again")
	}
	if can, _ := b.AwaitState(demo.SelfID); can {
		t.Error("the viewer can ask about themselves")
	}
}

// It is asked still after Tack was closed.
func TestAwaitIsKept(t *testing.T) {
	b, _, _ := serveRemote(t)
	w := b.Session().World
	w.Await("U1", true)
	w.Await("U2", true)
	w.Await("U2", false)
	raw, err := w.State("")
	if err != nil {
		t.Fatal(err)
	}
	c, _, _ := serveRemote(t)
	if err := c.Session().World.Restore(raw); err != nil {
		t.Fatal(err)
	}
	if got := c.Session().World; !got.Awaited("U1") || got.Awaited("U2") {
		t.Error("who is asked about isn't who was")
	}
}

// The socket and the round that asks how everybody is say it at the same time.
func TestAwaitTellsOnce(t *testing.T) {
	b, _, _ := serveRemote(t)
	b.introduce([]string{ana})
	const rounds = 50
	n := timesPushed(t, b, "desktop_notification", func() {
		for range rounds {
			b.Await(b.userID(ana), true)
			var wg sync.WaitGroup
			for range 4 {
				wg.Add(1)
				go func() { defer wg.Done(); b.cameBack(ana, "Available") }()
			}
			wg.Wait()
		}
	})
	if n != rounds {
		t.Errorf("told %d times of %d", n, rounds)
	}
}

// Somebody came while the viewer's notifications were paused. Once they aren't, how they are
// is asked again, and it is told only if Teams says they are still there.
func TestAwaitAfterPause(t *testing.T) {
	old := owedAgain
	owedAgain = 0
	t.Cleanup(func() { owedAgain = old })
	for _, c := range []struct {
		name, now string // what Teams answers then
		want      int
	}{{"there still", "Available", 1}, {"gone since", "Away", 0}, {"Teams doesn't answer", "", 0}} {
		b, p, _ := serveRemote(t)
		b.introduce([]string{ana, bia})
		w, who := b.Session().World, b.userID(ana)
		answers := func(state string) {
			p.set("POST /presence/getpresence/", `[{"mri":"`+ana+`","presence":{"availability":"`+state+`","activity":"`+state+`"}}]`)
		}
		answers("Available")
		b.setPresence(ana, "Busy", false)
		b.Await(who, true)
		w.Stand(false, time.Now().Add(time.Hour))
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		n := timesPushed(t, b, "desktop_notification", func() {
			turn := func() {
				select {
				case b.wake <- struct{}{}:
				default:
				}
			}
			turn()
			go func() { b.Follow(ctx); close(done) }()
			eventually(t, c.name+": she isn't known to be there", func() bool { return b.states.get(ana) == "Available" })
			time.Sleep(100 * time.Millisecond) // that answer is done with
			if !w.Awaited(who) {
				t.Errorf("%s: told in the pause", c.name)
			}
			if c.now == "" {
				p.mu.Lock()
				p.hook = func(string, string, string, bool) (int, string) { return 503, "{}" }
				p.mu.Unlock()
			} else {
				answers(c.now)
			}
			w.Stand(false, time.Time{})
			for range 20 {
				turn()
				time.Sleep(20 * time.Millisecond)
			}
		})
		cancel()
		<-done
		if n != c.want || w.Awaited(who) != (c.want == 0) {
			t.Errorf("%s: told %d times, and asked about still: %v", c.name, n, w.Awaited(who))
		}
	}
}

// With no client to show it nothing is told, and who is awaited is awaited still; whom it
// is about is kept at once.
func TestAwaitKeptAtOnce(t *testing.T) {
	b, _, _ := serveRemote(t)
	b.introduce([]string{ana})
	path := filepath.Join(t.TempDir(), "state.json")
	b.Keep(path)
	who := b.userID(ana)
	kept := func() bool {
		raw, _ := os.ReadFile(path)
		return strings.Contains(string(raw), `"awaited":["`+who+`"]`)
	}
	b.setPresence(ana, "Busy", false)
	b.Await(who, true)
	eventually(t, "it isn't kept", kept)
	b.setPresence(ana, "Available", false)
	if !b.Session().World.Awaited(who) {
		t.Error("told to nobody")
	}
	if !pushed(t, b, "desktop_notification", func() { b.setPresence(ana, "Available", false) }) {
		t.Error("not told once there is a client")
	}
	eventually(t, "it is kept after it was told", func() bool { return !kept() })
}

// Asking whether the viewer's notifications are paused leaves to be told what the client
// doesn't know of its schedule.
func TestPausedKeepsTheNews(t *testing.T) {
	b, _, _ := serveRemote(t)
	w := b.Session().World
	hours := func(from, to time.Duration) {
		now := time.Now()
		w.SetPrefs(map[string]any{"dnd_enabled": "true", "dnd_days": "every_day", "dnd_start_hour": now.Add(from).Format("15:04"), "dnd_end_hour": now.Add(to).Format("15:04")})
	}
	hours(-2*time.Hour, time.Hour)
	w.Beat()
	if !w.Paused() {
		t.Error("not paused in its hours")
	}
	hours(2*time.Hour, 4*time.Hour)
	if !pushed(t, b, "dnd_updated", func() {
		if w.Paused() {
			t.Error("paused before its hours")
		}
		w.Beat()
	}) {
		t.Error("the client isn't told of its new hours")
	}
}

// A conversation that Teams never gives doesn't hold what else is asked from time to time:
// who came back is told of all the same.
func TestAwaitWithOneRefused(t *testing.T) {
	old := owedAgain
	owedAgain = 0
	t.Cleanup(func() { owedAgain = old })
	b, p, call := serveRemote(t)
	b.introduce([]string{ana})
	w, who := b.Session().World, b.userID(ana)
	call("conversations.history", "channel", b.byConv[chatID])
	p.set("POST /presence/getpresence/", `[{"mri":"`+ana+`","presence":{"availability":"Available","activity":"Available"}}]`)
	p.set("/v1/users/ME/conversations?", `{"conversations":[{"id":"`+chatID+`","lastMessage":{"id":"1900000000000","messagetype":"Text","content":"oi","from":"8:orgid:ana"}}]}`)
	b.setPresence(ana, "Busy", false)
	b.Await(who, true)
	w.Stand(false, time.Now().Add(time.Hour))
	b.setPresence(ana, "Available", false) // in the pause
	w.Stand(false, time.Time{})
	p.mu.Lock()
	p.hook = func(_, url, _ string, _ bool) (int, string) {
		if strings.Contains(url, "/messages") {
			return 403, "{}"
		}
		return 0, ""
	}
	p.mu.Unlock()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	n := timesPushed(t, b, "desktop_notification", func() {
		go func() { b.Follow(ctx); close(done) }()
		eventually(t, "nobody is told", func() bool {
			select {
			case b.wake <- struct{}{}:
			default:
			}
			return !w.Awaited(who)
		})
	})
	cancel()
	<-done
	if n != 1 || p.count("/messages") == 0 {
		t.Errorf("told %d times, the conversation asked for %d", n, p.count("/messages"))
	}
}
