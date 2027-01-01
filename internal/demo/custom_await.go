package demo

import (
	"maps"
	"slices"
	"time"
)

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

// Awaiting are those the viewer wants to be told about.
func (w *World) Awaiting() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Sorted(maps.Keys(w.awaited))
}

// TakeAwaited is Await(user, false) that reports whether they were awaited: of those who
// ask at once, one is told so.
func (w *World) TakeAwaited(user string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	was := w.awaited[user]
	delete(w.awaited, user)
	return was
}

// Paused reports whether the viewer's own notifications are, by their hand or by their hours.
func (w *World) Paused() bool {
	now := time.Now()
	from, to, quiet := w.quietHours(now)
	w.mu.Lock()
	defer w.mu.Unlock()
	return now.Before(w.snooze) || quiet && !now.Before(from) && now.Before(to)
}
