package teams

import (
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

// Somebody came while the viewer's notifications were paused, and is there still when they
// aren't anymore; who left again isn't told of.
func TestAwaitAfterPause(t *testing.T) {
	b, _, _ := serveRemote(t)
	b.introduce([]string{ana, bia})
	w := b.Session().World
	for _, mri := range []string{ana, bia} {
		b.setPresence(mri, "Busy", false)
		b.Await(b.userID(mri), true)
	}
	w.Stand(false, time.Now().Add(time.Hour))
	b.setPresence(ana, "Available", false)
	b.setPresence(bia, "Available", false)
	b.setPresence(bia, "Away", false)
	if pushed(t, b, "desktop_notification", b.whoIsFree) {
		t.Error("told in the pause")
	}
	w.Stand(false, time.Time{})
	if n := timesPushed(t, b, "desktop_notification", func() { b.whoIsFree(); b.whoIsFree() }); n != 1 {
		t.Errorf("told %d times after it", n)
	}
	if w.Awaited(b.userID(ana)) || !w.Awaited(b.userID(bia)) {
		t.Error("who is awaited still isn't who didn't come")
	}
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
