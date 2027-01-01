package teams

import (
	"context"
	"crypto/tls"
	"errors"
	"log"
	"net"
	"sync"
	"time"
)

// A browser can lose the network for good when the computer only lost it for a moment: every
// request it makes fails or hangs, and its page still answers. Nothing came from Teams for
// forty minutes that way, with the computer's network fine. Opening the browser again is
// what brings it back.

// marooned is for how long the browser has not reached Teams.
type marooned struct {
	mu     sync.Mutex
	since  time.Time // the first try, in a row, that got no answer
	tries  int       // how many
	last   time.Time // when the browser was last opened again for it
	times  int       // how many times in a row that didn't help
	looked time.Time // when it was last seen whether the browser is what is wrong
	busy   bool      // it is being seen
}

const (
	// maroonedAfter is how long it takes to be one: a network that changes, and a computer
	// that wakes, need less to be back. It is how often it is seen, too.
	maroonedAfter = time.Minute
	// rescueAgain is how long the next time takes. Each one that doesn't help doubles it, up
	// to an hour: then it is Teams that doesn't answer.
	rescueAgain = 10 * time.Minute
)

// cutOff reports whether err is the network not taking a request anywhere. What the
// sign-in service answers came through it.
func cutOff(err error) bool {
	var no offlineError
	return unanswered(err) && !errors.Is(err, errClosed) && !(errors.As(err, &no) && no.answered)
}

// tell takes how a try begun at begun ended, and reports whether it is time to see if the
// browser is what is wrong: then seen has to be called.
func (m *marooned) tell(begun time.Time, err error) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !cutOff(err) {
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
	if m.busy || m.tries < 2 || now.Sub(m.since) < maroonedAfter || now.Sub(m.looked) < maroonedAfter ||
		!m.last.IsZero() && now.Sub(m.last) < min(rescueAgain<<max(m.times-1, 0), time.Hour) {
		return false
	}
	m.looked, m.busy = now, true
	return true
}

// seen is the end of it: whether the browser was opened again. When it wasn't, as with the
// computer's own network down, nothing was tried yet.
func (m *marooned) seen(again bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy = false; again {
		m.last, m.times = time.Now(), min(m.times+1, 4)
	}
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

// rescue opens the browser again if the computer reaches Teams and it doesn't, and reports
// whether it did. Not with a huddle on.
func (b *Bridge) rescue(ctx context.Context) bool {
	w, ok := b.remote.page.(interface{ Again(context.Context) bool })
	if !ok || b.lines.any() || !reachesTeams(ctx) {
		return false
	}
	log.Print("teams: o computador alcança o Teams e o navegador não; abro o navegador de novo")
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	if !w.Again(ctx) {
		log.Print("teams: o navegador já estava de saída, com o login aberto ou numa ligação")
		return false
	}
	return true
}

// any reports whether a huddle is on: its voice goes without the browser, and opening it
// again would have the huddle look for its way.
func (s *lines) any() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.on) > 0
}
