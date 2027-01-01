package teams

import (
	"context"
	"errors"
	"testing"
	"time"
)

// The browser is opened again when it has not reached Teams for a while: not for a
// moment, not for what Teams answers, and less and less often when it doesn't help.
func TestMarooned(t *testing.T) {
	now := time.Now()
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	hung, none := context.DeadlineExceeded, statusError{"x", 0}
	for _, c := range []struct {
		name string
		m    marooned
		at   []time.Duration
		errs []error
		want int
	}{
		{"one long try", marooned{}, []time.Duration{2 * time.Minute}, []error{hung}, 0},
		{"two, for a while", marooned{}, []time.Duration{2 * time.Minute, time.Minute}, []error{none, hung}, 1},
		{"two in a moment", marooned{}, []time.Duration{20 * time.Second, 0}, []error{none, none}, 0},
		{"it answered in between", marooned{}, []time.Duration{3 * time.Minute, 2 * time.Minute, 0}, []error{hung, nil, hung}, 0},
		{"what it answers is an error", marooned{}, []time.Duration{3 * time.Minute, 2 * time.Minute, 0}, []error{hung, statusError{"x", 503}, hung}, 0},
		{"it ended, and is opened by others", marooned{}, []time.Duration{3 * time.Minute, 2 * time.Minute, 0}, []error{hung, errClosed, hung}, 0},
		{"soon after the last time", marooned{last: ago(5 * time.Minute), times: 1}, []time.Duration{3 * time.Minute, 0}, []error{hung, hung}, 0},
		{"long after", marooned{last: ago(11 * time.Minute), times: 1}, []time.Duration{3 * time.Minute, 0}, []error{hung, hung}, 1},
		{"it didn't help twice", marooned{last: ago(11 * time.Minute), times: 2}, []time.Duration{3 * time.Minute, 0}, []error{hung, hung}, 0},
		{"it never helps", marooned{last: ago(61 * time.Minute), times: 4}, []time.Duration{3 * time.Minute, 0}, []error{hung, hung}, 1},
	} {
		n := 0
		for i, err := range c.errs {
			if c.m.tell(ago(c.at[i]), err) {
				n++
			}
		}
		if n != c.want {
			t.Errorf("%s: %d times, want %d", c.name, n, c.want)
		}
	}
	m := marooned{last: ago(time.Minute), times: 4}
	if m.tell(now, nil); m.times != 0 {
		t.Error("once it helped, the next time is soon again")
	}
}

// Rescued: another browser, with its page, when the computer reaches Teams; the same one
// when it is the computer that doesn't.
func TestRescue(t *testing.T) {
	was := reachesTeams
	t.Cleanup(func() { reachesTeams = was })
	w, back, _ := fakeBrowser(t)
	ctx := context.Background()
	if err := w.create(ctx, w.parked(), nil); err != nil {
		t.Fatal(err)
	}
	b := &Bridge{remote: &Remote{page: w}}
	first := whoAnswers(t, w)
	reachesTeams = func(context.Context) bool { return false }
	b.rescue(ctx)
	if got := whoAnswers(t, w); got != first {
		t.Errorf("with no network it is another browser: %s, not %s", got, first)
	}
	reachesTeams = func(context.Context) bool { return true }
	b.rescue(ctx)
	waitBack(t, back)
	second := whoAnswers(t, w)
	if second == first {
		t.Error("it is the same browser")
	}
	w.mu.Lock()
	w.signing = true
	w.mu.Unlock()
	b.rescue(ctx)
	w.mu.Lock()
	w.signing = false
	w.mu.Unlock()
	if got := whoAnswers(t, w); got != second {
		t.Error("it was opened again under somebody who signs in")
	}
	w.mu.Lock()
	dead, reviving := w.dead, w.reviving
	w.mu.Unlock()
	if dead != nil || reviving {
		t.Errorf("after it: dead %v, reviving %v", dead, reviving)
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		t.Error("canceled")
	}
}
