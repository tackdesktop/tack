package teams

import (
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
