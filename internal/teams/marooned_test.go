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
		m    *marooned
		at   []time.Duration
		errs []error
		want int
	}{
		{"one long try", &marooned{}, []time.Duration{2 * time.Minute}, []error{hung}, 0},
		{"two, for a while", &marooned{}, []time.Duration{2 * time.Minute, time.Minute}, []error{none, hung}, 1},
		{"two in a moment", &marooned{}, []time.Duration{20 * time.Second, 0}, []error{none, none}, 0},
		{"it answered in between", &marooned{}, []time.Duration{3 * time.Minute, 2 * time.Minute, 0}, []error{hung, nil, hung}, 0},
		{"what it answers is an error", &marooned{}, []time.Duration{3 * time.Minute, 2 * time.Minute, 0}, []error{hung, statusError{"x", 503}, hung}, 0},
		{"it ended, and is opened by others", &marooned{}, []time.Duration{3 * time.Minute, 2 * time.Minute, 0}, []error{hung, errClosed, hung}, 0},
		{"the sign-in service is busy", &marooned{}, []time.Duration{3 * time.Minute, 2 * time.Minute, 0}, []error{offlineError{"HTTP 429", true}, offlineError{"HTTP 503", true}, offlineError{"HTTP 429", true}}, 0},
		{"nor is it reached", &marooned{}, []time.Duration{3 * time.Minute, 2 * time.Minute}, []error{offlineError{"TypeError", false}, offlineError{"TypeError", false}}, 1},
		{"it was seen a moment ago", &marooned{looked: ago(30 * time.Second)}, []time.Duration{3 * time.Minute, 0}, []error{hung, hung}, 0},
		{"it is being seen", &marooned{busy: true}, []time.Duration{3 * time.Minute, 0}, []error{hung, hung}, 0},
		{"soon after the last time", &marooned{last: ago(5 * time.Minute), times: 1}, []time.Duration{3 * time.Minute, 0}, []error{hung, hung}, 0},
		{"long after", &marooned{last: ago(11 * time.Minute), times: 1}, []time.Duration{3 * time.Minute, 0}, []error{hung, hung}, 1},
		{"it didn't help twice", &marooned{last: ago(11 * time.Minute), times: 2}, []time.Duration{3 * time.Minute, 0}, []error{hung, hung}, 0},
		{"it never helps", &marooned{last: ago(61 * time.Minute), times: 4}, []time.Duration{3 * time.Minute, 0}, []error{hung, hung}, 1},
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
	m := &marooned{last: ago(time.Minute), times: 4}
	if m.tell(now, nil); m.times != 0 {
		t.Error("once it helped, the next time is soon again")
	}
}

// Hours without the computer's own network, or in a huddle, aren't tries that didn't help:
// the browser is opened again within a minute of when it can be.
func TestMaroonedAfterAnOutage(t *testing.T) {
	m, looks := &marooned{}, 0
	pass := func(d time.Duration) {
		for _, at := range []*time.Time{&m.since, &m.last, &m.looked} {
			if !at.IsZero() {
				*at = at.Add(-d)
			}
		}
	}
	for range 3 * 60 * 3 { // three hours, a try each 20 s
		if m.tell(time.Now(), context.DeadlineExceeded) {
			looks++
			m.seen(false)
		}
		pass(20 * time.Second)
	}
	if looks < 150 || looks > 180 {
		t.Errorf("seen %d times in three hours", looks)
	}
	waited := time.Duration(0)
	for !m.tell(time.Now(), context.DeadlineExceeded) {
		if waited += 20 * time.Second; waited > time.Minute {
			t.Fatal("the network is back, and it isn't opened again")
		}
		pass(20 * time.Second)
	}
	m.seen(true)
	pass(5 * time.Minute)
	if m.tell(time.Now(), context.DeadlineExceeded); m.tell(time.Now(), context.DeadlineExceeded) {
		t.Error("and again five minutes later")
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
	for what, on := range map[string]func(bool){
		"who signs in":         func(on bool) { w.signing = on },
		"who is in its window": func(on bool) { w.callWin, w.called = map[bool]string{true: "the-call"}[on], on },
		"who is in a huddle": func(on bool) {
			b.lines.mu.Lock()
			defer b.lines.mu.Unlock()
			b.lines.on = map[string]*line{}
			if on {
				b.lines.on["x"] = nil
			}
		},
	} {
		set := func(v bool) { w.mu.Lock(); defer w.mu.Unlock(); on(v) }
		set(true)
		did := b.rescue(ctx)
		set(false)
		if got := whoAnswers(t, w); did || got != second {
			t.Errorf("it was opened again under somebody %s", what)
		}
	}
	w.mu.Lock()
	w.callWin, w.called = "warm", false // loaded for a call that somebody answered elsewhere
	w.mu.Unlock()
	if !b.rescue(ctx) {
		t.Error("a window nobody was shown keeps it from being opened again")
	}
	waitBack(t, back)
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
