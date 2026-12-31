package huddle

import (
	"errors"
	"strings"
	"time"
)

// RaisedHand is the sticker of a raised hand, before a skin tone.
const RaisedHand = "raised_hand"

func isHand(sticker string) bool {
	return sticker == RaisedHand || strings.HasPrefix(sticker, RaisedHand+"::")
}

// errNotCarried: the call has no way to tell the others.
var errNotCarried = errors.New("huddle: this call doesn't carry that")

// Offers says what a huddle can show the others of the viewer: Slack's stickers,
// a raised hand and reactions. A Line has no stickers, and the rest when its
// call does.
func (s *Session) Offers() (stickers, hand, reactions bool) {
	if s.line == nil {
		return true, true, true
	}
	if l, ok := s.line.(HandLine); ok {
		hand, reactions = l.Carries()
	}
	return false, hand, reactions
}

// Reacts reports whether emoji can be a reaction in this huddle.
func (s *Session) Reacts(emoji string) bool {
	if s.line == nil {
		return true
	}
	l, ok := s.line.(HandLine)
	return ok && l.Reacts(emoji)
}

// lineHand is SetSticker on a Line. The hand goes up on the viewer's own tile at
// once, and comes down again if the others weren't told.
func (s *Session) lineHand(sticker string) error {
	l, ok := s.line.(HandLine)
	if !ok || sticker != "" && !isHand(sticker) {
		return errNotCarried
	}
	before := s.Sticker()
	s.setSticker(sticker)
	err := l.RaiseHand(sticker != "")
	if err != nil && s.Sticker() == sticker { // not changed again meanwhile
		s.setSticker(before)
	}
	return err
}

func (s *Session) lineReact(emoji string) error {
	l, ok := s.line.(HandLine)
	if !ok || !l.Reacts(emoji) {
		return errNotCarried
	}
	s.reacted(emoji)
	go func() {
		if err := l.React(emoji); err != nil {
			s.logf("huddle: reaction: %v", err)
			s.mu.Lock() // nobody saw it
			if p := s.person(s.o.SelfID); p.Reaction == emoji {
				p.Reaction, p.ReactedAt = "", time.Time{}
			}
			s.mu.Unlock()
			s.changed()
		}
	}()
	return nil
}
