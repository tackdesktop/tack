package teams

import (
	"context"
	"crypto/tls"
	"errors"
	"log"
	"net"
	"time"
)

// A browser can lose the network for good when the computer only lost it for a moment: every
// request it makes fails or hangs, and its page still answers. Nothing came from Teams for
// forty minutes that way, with the computer's network fine. Opening the browser again is
// what brings it back.

// marooned is for how long the browser has not reached Teams.
type marooned struct {
	since time.Time // the first try, in a row, that got no answer
	tries int       // how many
	last  time.Time // when the browser was last opened again for it
	times int       // how many times in a row that didn't help
}

const (
	// maroonedAfter is how long it takes to be one: a network that changes, and a computer
	// that wakes, need less to be back.
	maroonedAfter = time.Minute
	// rescueAgain is how long the next time takes. Each one that doesn't help doubles it, up
	// to an hour: then it is Teams that doesn't answer.
	rescueAgain = 10 * time.Minute
)

// tell takes how a try begun at begun ended, and reports whether it is time to see if the
// browser is what is wrong.
func (m *marooned) tell(begun time.Time, err error) bool {
	if err == nil || !unanswered(err) || errors.Is(err, errClosed) {
		m.since, m.tries = time.Time{}, 0
		if err == nil {
			m.times = 0
		}
		return false
	}
	if m.tries++; m.since.IsZero() {
		m.since = begun
	}
	now := time.Now()
	if m.tries < 2 || now.Sub(m.since) < maroonedAfter || !m.last.IsZero() && now.Sub(m.last) < min(rescueAgain<<max(m.times-1, 0), time.Hour) {
		return false
	}
	m.last, m.times = now, min(m.times+1, 4)
	return true
}

// reachesTeams reports whether the computer gets to Teams without the browser. It asks
// nothing there. A var for tests.
var reachesTeams = func(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	c, err := (&tls.Dialer{NetDialer: &net.Dialer{}}).DialContext(ctx, "tcp", "teams.cloud.microsoft:443")
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// rescue opens the browser again if the computer reaches Teams and it doesn't.
func (b *Bridge) rescue(ctx context.Context) {
	w, ok := b.remote.page.(interface{ Again(context.Context) bool })
	if !ok || !reachesTeams(ctx) {
		return
	}
	log.Print("teams: o computador alcança o Teams e o navegador não; abro o navegador de novo")
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	if !w.Again(ctx) {
		log.Print("teams: o navegador já estava de saída ou com o login aberto")
	}
}

// any reports whether a huddle is on: its voice goes without the browser, and opening it
// again would have the huddle look for its way.
func (s *lines) any() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.on) > 0
}
