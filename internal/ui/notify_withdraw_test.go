package ui

import (
	"testing"

	"github.com/some-du6e/clack/internal/desktop"
)

type takingCenter struct{ shown, taken []string }

func (*takingCenter) SetHandler(func(desktop.UserNotificationEvent)) {}
func (*takingCenter) Request(done func(bool, error))                 { done(true, nil) }
func (*takingCenter) Status(done func(desktop.UserNotificationAuth, error)) {
	done(desktop.AuthAuthorized, nil)
}
func (c *takingCenter) Show(n desktop.UserNotification, done func(error)) {
	c.shown = append(c.shown, n.ID)
	done(nil)
}
func (c *takingCenter) Withdraw(id string) { c.taken = append(c.taken, id) }

// A call's notification goes when it stops ringing, its buttons with it; one
// taken back before it showed never does.
func TestWithdrawNote(t *testing.T) {
	c := &takingCenter{}
	m := newMacNotifier(&webNoteSys{macNoteSys: c})
	pressed := 0
	note := func(id string) *desktopNote {
		return &desktopNote{ID: id, Activated: func(toastActivation) { pressed++ }}
	}
	_ = m.NotifyNote(note("a"))
	m.Withdraw("a")
	m.respond(desktop.UserNotificationEvent{ID: "a", Kind: "click"})
	if len(c.shown) != 1 || len(c.taken) != 1 || c.taken[0] != "a" || pressed != 0 {
		t.Fatalf("shown %v, taken %v, pressed %d", c.shown, c.taken, pressed)
	}
	m.Withdraw("b")
	_ = m.NotifyNote(note("b"))
	if len(c.shown) != 1 {
		t.Error("one taken back before it showed came up")
	}
	_ = m.NotifyNote(note("b"))
	if len(c.shown) != 2 {
		t.Error("its id is shut for good")
	}
}
