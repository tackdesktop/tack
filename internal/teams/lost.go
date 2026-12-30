package teams

import "time"

// search is when to look for another way after a huddle's sound went, and when
// to stop. One that broke for a moment comes back by itself, and looking for
// another gives up the one there was.
type search struct {
	theirs bool      // they called: they look first, since two at once undo each other
	since  time.Time // the sound went
	next   time.Time // when to look
	hurry  bool      // it surely won't come back by itself
}

const (
	lostFor    = 40 * time.Second // a call without a way through goes on looking for one for that long
	lookAfter  = 5 * time.Second  // on top of the five it takes to be sure that nothing comes
	lookAgain  = 10 * time.Second // an answer, and the way it opens, take that long
	lookSoon   = 2 * time.Second  // when it couldn't even be asked for
	lookSecond = 4 * time.Second
	oursFor    = 8 * time.Second  // what the other of two Tacks asked for waits for the answer to ours that long
	closedFor  = 10 * time.Second // they closed the connection, and may be about to offer another
)

// lost is called every second without sound: with the connection's state, and
// whether the computer is on another network since.
func (s *search) lost(state string, moved bool, now time.Time) (look, over bool) {
	second := s.second()
	hurry := moved || state == "failed"
	if s.since.IsZero() {
		s.since, s.hurry = now, hurry
		s.next = now.Add(second)
		if !hurry {
			s.next = s.next.Add(lookAfter)
		}
	} else if hurry && !s.hurry {
		s.hurry = true
		if at := now.Add(second); at.Before(s.next) {
			s.next = at
		}
	}
	if now.Sub(s.since) >= lostFor {
		return false, true
	}
	if now.Before(s.next) {
		return false, false
	}
	s.next = now.Add(lookAgain + second)
	return true, false
}

func (s *search) second() time.Duration {
	if s.theirs {
		return lookSecond
	}
	return 0
}

// agreed: they asked for another way, and it was answered. It needs its time.
func (s *search) agreed(now time.Time) {
	if at := now.Add(lookAgain + s.second()); at.After(s.next) {
		s.next = at
	}
}

// again: what was agreed on can't work.
func (s *search) again(now time.Time) { s.next = now }

// failed: it couldn't be asked for.
func (s *search) failed(now time.Time) { s.next = now.Add(lookSoon) }

// found ends it.
func (s *search) found() { *s = search{theirs: s.theirs} }
