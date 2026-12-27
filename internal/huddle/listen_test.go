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
	var hear func(Heard)
	e, fail := ear{make(chan bool)}, errors.New("no")
	s := &Session{line: noLine{}, join: &joinInfo{}, people: map[string]*Participant{}}
	s.o.Logf = t.Logf
	s.o.Listen = func(_ string, f func(Heard)) (Listener, error) { return nil, fail }
	if err := s.StartEventLog(context.Background()); !errors.Is(err, fail) {
		t.Fatal(err)
	}
	if on, _ := s.EventLog(); on {
		t.Error("on after failing")
	}
	s.o.Listen = func(_ string, f func(Heard)) (Listener, error) { hear = f; return e, nil }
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
