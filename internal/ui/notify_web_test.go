package ui

import (
	"errors"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/desktop"
)

type refusingCenter struct {
	err  error
	auth desktop.UserNotificationAuth
}

func (refusingCenter) SetHandler(func(desktop.UserNotificationEvent)) {}
func (r refusingCenter) Request(done func(bool, error))               { done(false, r.err) }
func (r refusingCenter) Status(done func(desktop.UserNotificationAuth, error)) {
	done(r.auth, nil)
}
func (r refusingCenter) Show(_ desktop.UserNotification, done func(error)) {
	done(errors.New("not allowed"))
}

func TestNotificationStandIn(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		auth desktop.UserNotificationAuth
		want bool
	}{
		"macOS refuses the app":                    {errors.New("UNErrorDomain 1"), desktop.AuthNotDetermined, true},
		"the person said no":                       {nil, desktop.AuthDenied, false},
		"off in System Settings, as macOS says it": {errors.New("UNErrorDomain 1"), desktop.AuthDenied, false},
	} {
		shown := make(chan desktop.UserNotification, 1)
		w := &webNoteSys{macNoteSys: refusingCenter{c.err, c.auth}, other: func(n desktop.UserNotification, clicked func()) error {
			shown <- n
			clicked()
			return nil
		}}
		clicks := make(chan string, 1)
		w.SetHandler(func(e desktop.UserNotificationEvent) { clicks <- e.Kind + e.ID })
		w.Request(func(bool, error) {})
		answered := make(chan error, 1)
		w.Show(desktop.UserNotification{ID: "1"}, func(err error) { answered <- err })
		err := <-answered
		if got := len(shown) == 1; got != c.want || (err == nil) != c.want {
			t.Errorf("%s: shown %v, error %v", name, got, err)
		}
		if c.want {
			select {
			case k := <-clicks:
				if k != "click1" {
					t.Error(k)
				}
			case <-time.After(time.Second):
				t.Error("no click")
			}
		}
	}
}
