package ui

import (
	"log"
	"sync"

	"github.com/some-du6e/clack/internal/desktop"
)

// NoteService shows a notification some other way than the system's own.
type NoteService func(n desktop.UserNotification, clicked func()) error

// webNoteSys is Notification Center with a stand-in: macOS refuses the
// notifications of an app signed without a certificate, with an error
// instead of a "no" from the person. A "no" is respected.
type webNoteSys struct {
	macNoteSys
	other NoteService

	mu      sync.Mutex
	refused bool
	on      func(desktop.UserNotificationEvent)
}

func (w *webNoteSys) refuse(err error) {
	w.mu.Lock()
	first := !w.refused
	w.refused = true
	w.mu.Unlock()
	if first {
		log.Printf("notify: macOS refuses this app's notifications (%v), using the browser's", err)
	}
}

func (w *webNoteSys) isRefused() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.refused
}

func (w *webNoteSys) SetHandler(on func(desktop.UserNotificationEvent)) {
	w.mu.Lock()
	w.on = on
	w.mu.Unlock()
	w.macNoteSys.SetHandler(on)
}

func (w *webNoteSys) Request(done func(bool, error)) {
	w.macNoteSys.Request(func(granted bool, err error) {
		if err == nil {
			done(granted, nil)
			return
		}
		// macOS answers with the same error when the person said no
		w.macNoteSys.Status(func(st desktop.UserNotificationAuth, _ error) {
			if st == desktop.AuthDenied {
				log.Print("notify: notifications are off for this app in System Settings, Notifications")
				done(false, nil)
				return
			}
			w.refuse(err)
			done(true, nil)
		})
	})
}

func (w *webNoteSys) Status(done func(desktop.UserNotificationAuth, error)) {
	if w.isRefused() {
		done(desktop.AuthAuthorized, nil)
		return
	}
	w.macNoteSys.Status(done)
}

func (w *webNoteSys) Show(n desktop.UserNotification, done func(error)) {
	show := func() {
		go func() {
			done(w.other(n, func() {
				w.mu.Lock()
				on := w.on
				w.mu.Unlock()
				if on != nil {
					on(desktop.UserNotificationEvent{ID: n.ID, Kind: "click", Index: -1})
				}
			}))
		}()
	}
	if w.isRefused() {
		show()
		return
	}
	w.macNoteSys.Show(n, func(err error) {
		if err != nil && w.isRefused() {
			show()
			return
		}
		done(err)
	})
}

// Withdraw takes back macOS's; the browser's go away on their own.
func (w *webNoteSys) Withdraw(id string) {
	if t, ok := w.macNoteSys.(macNoteTaker); ok {
		t.Withdraw(id)
	}
}
