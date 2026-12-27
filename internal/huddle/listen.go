package huddle

import "time"

// Heard is something said in a call, as the computer's own transcription hears
// it. The same ID comes again until it is no longer Partial.
type Heard struct {
	ID      string
	User    string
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

func (s *Session) heard(h Heard) {
	s.mu.Lock()
	if s.events {
		s.captionLocked(Caption{ID: h.ID, UserID: h.User, Text: h.Text, Partial: h.Partial, At: time.Now()})
	}
	s.mu.Unlock()
	s.changed()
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
