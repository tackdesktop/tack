package demo

import "time"

// Await keeps that the viewer wants to be told once user is available, or doesn't anymore.
func (w *World) Await(user string, on bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.awaited == nil {
		w.awaited = map[string]bool{}
	}
	if on {
		w.awaited[user] = true
	} else {
		delete(w.awaited, user)
	}
}

func (w *World) Awaited(user string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.awaited[user]
}

// Paused reports whether the viewer's own notifications are, by their hand or by their hours.
func (w *World) Paused() bool {
	w.snoozeStatus() // the hours that come next, or go on
	now := time.Now()
	w.mu.Lock()
	defer w.mu.Unlock()
	from, to := w.quietTold[0], w.quietTold[1]
	return now.Before(w.snooze) || from <= now.Unix() && now.Unix() < to
}
