package huddle

// Ringing says someone is being called. Until they answer, the viewer is
// alone in the huddle and hears what is played to who waits there.
func (l *Leg) Ringing() {
	l.s.mu.Lock()
	l.s.ringing = l.s.phase == Connecting
	l.s.mu.Unlock()
	l.s.changed()
}
