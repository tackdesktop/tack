package agenda

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

var monday = time.Date(2026, 3, 9, 0, 0, 0, 0, time.Local)

func ev(id string, from, to float64) Event {
	at := func(h float64) time.Time { return monday.Add(time.Duration(h * float64(time.Hour))) }
	return Event{ID: id, Start: at(from), End: at(to)}
}

func TestLay(t *testing.T) {
	for name, c := range map[string]struct {
		in   []Event
		want string
	}{
		"alone":               {[]Event{ev("a", 9, 10)}, "a 540-600 0+1/1"},
		"one after another":   {[]Event{ev("a", 9, 10), ev("b", 10, 11)}, "a 540-600 0+1/1, b 600-660 0+1/1"},
		"side by side":        {[]Event{ev("b", 9.5, 10.5), ev("a", 9, 10)}, "a 540-600 0+1/2, b 570-630 1+1/2"},
		"a freed column":      {[]Event{ev("a", 9, 12), ev("b", 9, 10), ev("c", 10, 11)}, "a 540-720 0+1/2, b 540-600 1+1/2, c 600-660 1+1/2"},
		"wide where free":     {[]Event{ev("a", 9, 10), ev("b", 9, 10), ev("c", 9, 12), ev("d", 10.5, 11)}, "c 540-720 0+1/3, a 540-600 1+1/3, b 540-600 2+1/3, d 630-660 1+2/3"},
		"short":               {[]Event{ev("a", 9, 9.1)}, "a 540-560 0+1/1"},
		"at midnight":         {[]Event{ev("a", 23.9, 24)}, "a 1420-1440 0+1/1"},
		"from the day before": {[]Event{ev("a", -2, 1)}, "a 0-60 0+1/1"},
		"into the next":       {[]Event{ev("a", 23, 26)}, "a 1380-1440 0+1/1"},
		"other days, long":    {[]Event{ev("a", -5, 0), ev("b", 24, 25), ev("c", 1, 26)}, ""},
	} {
		var got []string
		for _, b := range Lay(monday, c.in) {
			got = append(got, fmt.Sprintf("%s %d-%d %d+%d/%d", b.ID, b.From, b.To, b.Col, b.Span, b.Of))
		}
		if s := strings.Join(got, ", "); s != c.want {
			t.Errorf("%s: %s, want %s", name, s, c.want)
		}
	}
}

func TestBars(t *testing.T) {
	var days []time.Time
	for i := range 5 {
		days = append(days, monday.AddDate(0, 0, i))
	}
	all := func(id string, from, to float64) Event { e := ev(id, from*24, to*24); e.AllDay = true; return e }
	got, lines := Bars(days, []Event{all("one", 1, 2), all("before", -3, 2), all("later", 3, 9), all("out", 7, 8), ev("hours", 9, 10)})
	s := ""
	for _, b := range got {
		s += fmt.Sprintf("%s %d-%d %d; ", b.ID, b.First, b.Last, b.Line)
	}
	if want := "before 0-1 0; one 1-1 1; later 3-4 0; "; s != want || lines != 2 {
		t.Errorf("%s(%d lines), want %s", s, lines, want)
	}
}

// No two boxes of a day may cover each other.
func TestLayNeverCovers(t *testing.T) {
	seed := uint32(7)
	next := func(n int) int { seed = seed*1664525 + 1013904223; return int(seed>>8) % n }
	for range 300 {
		var es []Event
		for i := range 1 + next(14) {
			from := float64(next(90)) / 4
			es = append(es, ev(fmt.Sprint(i), from, from+float64(1+next(12))/4))
		}
		bs := Lay(monday, es)
		if len(bs) != len(es) {
			t.Fatalf("%d of %d placed", len(bs), len(es))
		}
		for i, a := range bs {
			if a.Span < 1 || a.Col+a.Span > a.Of || a.From >= a.To || a.To > 24*60 {
				t.Fatalf("bad box %+v", a)
			}
			for _, b := range bs[:i] {
				if a.From < b.To && b.From < a.To && (a.Of != b.Of || a.Col < b.Col+b.Span && b.Col < a.Col+a.Span) {
					t.Fatalf("%+v covers %+v", a, b)
				}
			}
		}
	}
}
