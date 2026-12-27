package huddle

import (
	"context"
	"errors"
	"testing"
	"time"
)

type noLine struct{}

func (noLine) Run(context.Context, *Leg) error { return nil }
func (noLine) SetMuted(bool)                   {}

type ear struct{ closed chan bool }

func (ear) Mine([]int16)   {}
func (ear) Theirs([]int16) {}
func (e ear) Close()       { close(e.closed) }

// A Line's captions are made here: Slack is asked nothing, the text of a
// sentence settles in its place, and turning them off ends the listening.
func TestLocalCaptions(t *testing.T) {
	var hear func(Heard) string
	e, fail := ear{make(chan bool)}, errors.New("no")
	s := &Session{line: noLine{}, join: &joinInfo{}, people: map[string]*Participant{}}
	s.o.Logf = t.Logf
	s.o.Listen = func(_ string, f func(Heard) string) (Listener, error) { return nil, fail }
	if err := s.StartEventLog(context.Background()); !errors.Is(err, fail) {
		t.Fatal(err)
	}
	if on, _ := s.EventLog(); on {
		t.Error("on after failing")
	}
	s.o.Listen = func(_ string, f func(Heard) string) (Listener, error) { hear = f; return e, nil }
	if err := s.StartEventLog(context.Background()); err != nil {
		t.Fatal(err)
	}
	hear(Heard{ID: "a", User: "U1", Text: "hel", Partial: true})
	hear(Heard{ID: "b", User: "U2", Text: "hi"})
	hear(Heard{ID: "a", User: "U1", Text: "hello"})
	s.mu.Lock()
	l := s.lines
	s.mu.Unlock()
	if len(l) != 3 || l[1].Text != "hello" || l[1].Partial || l[2].UserID != "U2" {
		t.Errorf("%+v", l)
	}
	if s.listening() == nil {
		t.Error("nobody gets the sound")
	}
	if err := s.StopEventLog(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-e.closed:
	case <-time.After(5 * time.Second):
		t.Error("still listening")
	}
	hear(Heard{ID: "c", User: "U1", Text: "late"})
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.lines) != 0 {
		t.Error("captions after they were turned off")
	}
}

// In a group the call's sound is one mix, which names who is in it.
func TestWhoSaidIt(t *testing.T) {
	s := &Session{line: noLine{}, join: &joinInfo{}, people: map[string]*Participant{}, events: true}
	s.o.Logf = t.Logf
	(&Leg{s: s}).People([]LinePerson{{User: "U1", Source: 11}, {User: "U2", Source: 22}, {User: "U3"}})
	now := time.Now()
	say := func(ago time.Duration, level float64, sources ...uint32) {
		s.mu.Lock()
		s.talkLocked(sources, level, now.Add(-ago))
		s.mu.Unlock()
	}
	for i := range 20 {
		say(time.Minute-time.Duration(i)*talkStep, .3, 11) // long ago
	}
	for i := range 10 {
		say(1500*time.Millisecond-time.Duration(i)*talkStep, .3, 22, 99)
		say(1500*time.Millisecond-time.Duration(i)*talkStep, .001, 11) // breathing
	}
	say(300*time.Millisecond, .3, 11, 22)
	if u := s.heard(Heard{ID: "a", Text: "hi", Partial: true}); u != "U2" {
		t.Errorf("it was %q", u)
	}
	if u := s.heard(Heard{ID: "a", Text: "hi there"}); u != "U2" || len(s.began) != 0 {
		t.Errorf("it was %q, %d left", u, len(s.began))
	}
	if !s.people["U2"].Speaking(now) || s.people["U3"].Speaking(now) {
		t.Error("the one speaking doesn't show")
	}
	if u := s.heard(Heard{ID: "b", User: "U9", Text: "me"}); u != "U9" {
		t.Errorf("a known speaker became %q", u)
	}
	s.talks = nil
	if u := s.heard(Heard{ID: "c", Text: "?", Else: "others"}); u != "others" {
		t.Errorf("nobody was named, and it was %q", u)
	}
	(&Leg{s: s}).People([]LinePerson{{User: "U3"}})
	say(0, .3)
	if !s.people["U3"].Speaking(now) {
		t.Error("in a call with one person, they don't show as speaking")
	}
}
