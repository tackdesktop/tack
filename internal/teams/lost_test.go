package teams

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

func TestSearch(t *testing.T) {
	type at struct {
		state string
		moved bool
	}
	// run gives the seconds it looks at, and the one it gives up at
	run := func(s *search, secs int, how func(sec int) at) (looks []int, over int) {
		t0 := time.Now()
		for sec := range secs {
			h := how(sec)
			look, end := s.lost(h.state, h.moved, t0.Add(time.Duration(sec)*time.Second))
			if look {
				looks = append(looks, sec)
			}
			if end {
				return looks, sec
			}
		}
		return looks, -1
	}
	always := func(state string, moved bool) func(int) at { return func(int) at { return at{state, moved} } }
	for _, c := range []struct {
		what   string
		theirs bool
		how    func(int) at
		looks  []int
	}{
		{"it may come back", false, always("disconnected", false), []int{5, 15, 25, 35}},
		{"they called", true, always("disconnected", false), []int{9, 23, 37}},
		{"another network", false, always("disconnected", true), []int{0, 10, 20, 30}},
		{"another network, they called", true, always("disconnected", true), []int{4, 18, 32}},
		{"it failed", false, always("failed", false), []int{0, 10, 20, 30}},
		{"moved a little later", false, func(s int) at { return at{"disconnected", s >= 2} }, []int{2, 12, 22, 32}},
		{"moved after it looked", false, func(s int) at { return at{"disconnected", s >= 7} }, []int{5, 7, 17, 27, 37}},
	} {
		if looks, over := run(&search{theirs: c.theirs}, 60, c.how); !slices.Equal(looks, c.looks) || over != 40 {
			t.Errorf("%s: looks at %v, over at %d", c.what, looks, over)
		}
	}

	// a request hung: what counts is the time, not how often it was asked
	s, t0 := &search{}, time.Now()
	s.lost("disconnected", false, t0)
	if _, over := s.lost("disconnected", false, t0.Add(41*time.Second)); !over {
		t.Error("it goes on after 41 seconds")
	}
	s = &search{}
	s.lost("failed", false, t0)
	s.failed(t0.Add(time.Second))
	if look, _ := s.lost("failed", false, t0.Add(3*time.Second)); !look {
		t.Error("it doesn't ask again soon")
	}
	s = &search{} // they asked, and it was answered just before we would have
	s.lost("disconnected", false, t0)
	s.agreed(t0.Add(4 * time.Second))
	for sec, want := range map[int]bool{5: false, 13: false} {
		if look, _ := s.lost("disconnected", false, t0.Add(time.Duration(sec)*time.Second)); look != want {
			t.Errorf("agreed at 4 seconds, and at %d it looks: %v", sec, look)
		}
	}
	if look, _ := s.lost("disconnected", false, t0.Add(14*time.Second)); !look {
		t.Error("what was agreed on brought nothing, and it doesn't look")
	}
	s = &search{theirs: true}
	s.lost("failed", false, t0)
	if s.found(); fmt.Sprint(*s) != fmt.Sprint(search{theirs: true}) {
		t.Errorf("found: %+v", *s)
	}
}
