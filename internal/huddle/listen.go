package huddle

import "time"

// Heard is something said in a call, as the computer's own transcription hears
// it. The same ID comes again until it is no longer Partial.
type Heard struct {
	ID      string
	User    string // "" for whoever of the others was speaking
	Else    string // who to show when nobody knows
	Text    string
	Partial bool
}

// Listener gets a call's sound while its transcript is on. Its methods don't
// wait.
type Listener interface {
	Mine(pcm []int16)   // 48 kHz mono; not called while muted
	Theirs(pcm []int16) // 48 kHz stereo
	Close()
}

// Local reports whether captions are made on this computer.
func (s *Session) Local() bool { return s.line != nil && s.o.Listen != nil }

func (s *Session) startListening() error {
	l, err := s.o.Listen(s.Channel(), s.heard)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.ended || s.listener != nil {
		s.mu.Unlock()
		l.Close()
		return nil
	}
	s.listener = l
	s.mu.Unlock()
	return nil
}

func (s *Session) stopListening() {
	s.mu.Lock()
	l := s.listener
	s.listener = nil
	s.mu.Unlock()
	if l != nil {
		go l.Close() // it waits for the last words
	}
}

func (s *Session) listening() Listener {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listener
}

// talk is a moment in which user could be heard.
type talk struct {
	at   time.Time
	user string
}

const (
	talkStep  = 100 * time.Millisecond
	talkKeep  = 2 * time.Minute
	talkLoud  = 0.02
	talkDelay = 2 * time.Second // a text comes this long after its first words
)

// talkLocked notes who is in a packet of the call's mix: the mixer names its
// sources in it. Callers hold mu.
func (s *Session) talkLocked(sources []uint32, level float64, now time.Time) {
	if level < talkLoud {
		return
	}
	if len(sources) == 0 { // a call with one person has no mix
		var only *Participant
		for _, p := range s.people {
			if p.Self || !p.InMedia {
				continue
			}
			if only != nil {
				return
			}
			only = p
		}
		if only != nil && s.line != nil {
			only.SpokeAt = now
		}
		return
	}
	for _, c := range sources {
		u := s.voices[c]
		if u == "" {
			continue
		}
		if p := s.people[u]; p != nil {
			p.SpokeAt = now
		}
		recent := false
		for i := len(s.talks) - 1; i >= 0 && now.Sub(s.talks[i].at) < talkStep; i-- {
			recent = recent || s.talks[i].user == u
		}
		if !recent {
			s.talks = append(s.talks, talk{now, u})
		}
	}
	i := 0
	for i < len(s.talks) && now.Sub(s.talks[i].at) > talkKeep {
		i++
	}
	s.talks = s.talks[i:]
}

// spokeLocked is who was heard the most since from, "" when nobody was named.
func (s *Session) spokeLocked(from time.Time) string {
	n, best := map[string]int{}, ""
	for _, t := range s.talks {
		if t.at.Before(from) {
			continue
		}
		if n[t.user]++; n[t.user] > n[best] {
			best = t.user
		}
	}
	return best
}

// heard shows h and returns whose words they are.
func (s *Session) heard(h Heard) string {
	s.mu.Lock()
	if h.User == "" {
		now := time.Now()
		if s.began == nil {
			s.began = map[string]time.Time{}
		}
		from, known := s.began[h.ID]
		if !known {
			from = now.Add(-talkDelay)
			s.began[h.ID] = from
		}
		if !h.Partial {
			delete(s.began, h.ID)
		}
		if h.User = s.spokeLocked(from); h.User == "" {
			h.User = h.Else
		}
	}
	if s.events {
		s.captionLocked(Caption{ID: h.ID, UserID: h.User, Text: h.Text, Partial: h.Partial, At: time.Now()})
	}
	s.mu.Unlock()
	s.changed()
	return h.User
}

// captionLocked puts c in the log, over its earlier version. Callers hold mu.
func (s *Session) captionLocked(c Caption) {
	replaced := false
	for i := range s.lines {
		if s.lines[i].ID == c.ID && c.ID != "" {
			s.lines[i] = c
			replaced = true
		}
	}
	if !replaced {
		s.lines = append(s.lines, c)
	}
	if len(s.lines) > maxEventLines {
		s.lines = append(s.lines[:0], s.lines[len(s.lines)-maxEventLines:]...)
	}
}
