package demo

import (
	"log"
	"time"
)

// A channel joined for a while ("Join…", "Just for today"). Slack ends the membership
// itself; the service has nothing of the kind: this process keeps until when, and takes the
// channel out of the list then, or at the next start.

// visit has the viewer in ch until then, and with zero for good.
func (w *World) visit(ch string, until int64) {
	w.mu.Lock()
	was := w.visits[ch]
	if until > 0 {
		if w.visits == nil {
			w.visits = map[string]int64{}
		}
		w.visits[ch] = until
	} else {
		delete(w.visits, ch)
	}
	w.visitRest = time.Time{}
	w.mu.Unlock()
	if was != until && w.custom != nil && w.custom.Planned != nil {
		w.custom.Planned()
	}
}

// NextVisitEnd is when the next one is over, the zero time with none.
func (w *World) NextVisitEnd() (at time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, until := range w.visits {
		if t := time.Unix(until, 0); at.IsZero() || t.Before(at) {
			at = t
		}
	}
	return at
}

func (w *World) knows(ch string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, ok := w.convLocked(ch)
	return ok
}

// EndVisits takes out the channels whose time is over, and reports whether any was. One the
// service doesn't let go of is tried again in a while.
func (w *World) EndVisits(now time.Time) (changed bool) {
	c := w.channels()
	if c == nil {
		return false
	}
	w.mu.Lock()
	var over []string
	if !now.Before(w.visitRest) {
		for ch, until := range w.visits {
			if until <= now.Unix() {
				over = append(over, ch)
			}
		}
	}
	w.mu.Unlock()
	for _, ch := range over {
		if !w.knows(ch) || c.Show(ch, false) != nil { // its team didn't come in this start's list
			w.mu.Lock()
			w.visitRest = now.Add(5 * time.Minute)
			w.mu.Unlock()
			continue
		}
		log.Print("teams: acabou o tempo num canal")
		w.unwelcome(ch)
		w.leave(ch)
		changed = true
	}
	return changed
}
