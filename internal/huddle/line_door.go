package huddle

import (
	"context"
	"errors"
)

// DoorLine is a Line whose call may keep people waiting to come in, and in which
// the others can be muted or sent away.
type DoorLine interface {
	// Doors reports whether the viewer may mute the others, and send them away.
	Doors() (mute, remove bool)
	// Admit lets in somebody of State.Knocking, and returns once they are in.
	Admit(ctx context.Context, user string) error
	// Remove sends somebody away, from the call or from its door.
	Remove(ctx context.Context, user string) error
	Mute(ctx context.Context, user string) error
}

// Knocking sets who asks to come in, the first first: Slack's knockingUsers.
func (l *Leg) Knocking(users []string) {
	l.s.mu.Lock()
	l.s.knocking = users
	l.s.mu.Unlock()
	l.s.changed()
}

// CanMutePeople reports whether the viewer may mute the others.
func (s *Session) CanMutePeople() bool {
	if s.line == nil {
		return s.o.Client != nil
	}
	l, ok := s.line.(DoorLine)
	if !ok {
		return false
	}
	mute, _ := l.Doors()
	return mute
}

// CanRemovePeople reports whether the viewer may send the others away.
func (s *Session) CanRemovePeople() bool {
	l, ok := s.line.(DoorLine)
	if !ok {
		return false
	}
	_, remove := l.Doors()
	return remove
}

// MutePerson mutes somebody else: Slack's sendMuteRequest, which each client obeys
// itself, or the call.
func (s *Session) MutePerson(ctx context.Context, p Participant) error {
	if s.line == nil {
		return s.SendPeer(TopicData, &PeerMessage{MuteRequest: &MuteRequest{PeerID: p.AttendeeID}})
	}
	l, err := s.door()
	if err != nil {
		return err
	}
	return l.Mute(ctx, p.UserID)
}

// Admit lets in somebody who asks to come in.
func (s *Session) Admit(ctx context.Context, user string) error {
	l, err := s.door()
	if err != nil {
		return err
	}
	return l.Admit(ctx, user)
}

// Decline turns away somebody who asks to come in. They are off the list at once.
func (s *Session) Decline(ctx context.Context, user string) error {
	l, err := s.door()
	if err != nil {
		return err
	}
	s.mu.Lock()
	var left []string
	for _, u := range s.knocking {
		if u != user {
			left = append(left, u)
		}
	}
	s.knocking = left
	s.mu.Unlock()
	s.changed()
	return l.Remove(ctx, user)
}

// RemovePerson sends somebody away from the huddle.
func (s *Session) RemovePerson(ctx context.Context, user string) error {
	l, err := s.door()
	if err != nil {
		return err
	}
	return l.Remove(ctx, user)
}

func (s *Session) door() (DoorLine, error) {
	if l, ok := s.line.(DoorLine); ok {
		return l, nil
	}
	return nil, errors.New("huddle: this call has no door")
}
