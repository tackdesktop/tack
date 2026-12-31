package huddle

import (
	"encoding/binary"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/pion/rtp"
)

// numbers keeps those of the packets that went, and when.
type numbers struct {
	mu   sync.Mutex
	went []int
	err  error
}

func (l *numbers) WriteRTP(h *rtp.Header, b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.went = append(l.went, int(binary.BigEndian.Uint16(b))<<16|int(h.SequenceNumber))
	return len(b), l.err
}
func (l *numbers) Write(b []byte) (int, error) { return len(b), nil }

func TestPicturesAreSpreadOut(t *testing.T) {
	for name, c := range map[string]struct {
		bps, packets int
		most         int // in a step
		from, to     time.Duration
	}{
		"a small one":              {1_500_000, 2, 2, 0, 0},
		"one of the camera's":      {1_500_000, 10, 3, ms(15), ms(35)},
		"a whole one":              {1_500_000, 60, 4, ms(120), paceHolds},
		"a whole one of a screen":  {2_500_000, 200, 7, ms(150), paceHolds},
		"over a line with no room": {150_000, 30, 2, ms(150), paceHolds},
	} {
		p := &pacer{runs: true} // the test sends
		p.bps.Store(int64(c.bps))
		now := time.Now()
		p.put(parcel{b: make([]byte, 1200)}, now.Add(-time.Second))
		p.due(now.Add(-time.Second)) // one before
		for range c.packets {
			p.put(parcel{b: make([]byte, 1200)}, now)
		}
		went, last := 0, time.Duration(0)
		for at := time.Duration(0); went < c.packets && at < time.Second; at += paceStep {
			out, _ := p.due(now.Add(at))
			if went, last = went+len(out), at; len(out) > c.most {
				t.Errorf("%s: %d packets at once after %v", name, len(out), at)
			}
		}
		if went != c.packets || last < c.from || last > c.to {
			t.Errorf("%s: %d of %d went within %v", name, went, c.packets, last)
		}
		if p.waiting != 0 {
			t.Errorf("%s: %d bytes are left", name, p.waiting)
		}
	}
}

// On a computer that is too busy to send in time what is late goes at once: no
// packet waits for longer than it would anyway.
func TestPacerOnABusyComputer(t *testing.T) {
	for _, every := range []time.Duration{paceStep, ms(100), ms(200), ms(400)} {
		p := &pacer{runs: true}
		p.bps.Store(1_500_000)
		t0, worst, most := time.Now(), time.Duration(0), 0
		next := every
		for at := time.Duration(0); at < 30*time.Second; at += paceStep {
			if at%(65*time.Millisecond) == 0 { // a picture, now and then a whole one
				for range 10 + 50*b2i(at%(13*65*time.Millisecond) == 0) {
					p.put(parcel{b: make([]byte, 1200), h: rtp.Header{Timestamp: uint32(at / time.Millisecond)}}, t0.Add(at))
				}
			}
			most = max(most, p.waiting)
			if at < next {
				continue
			}
			next = at + every
			out, _ := p.due(t0.Add(at))
			p.runs = true // or it sends by itself, by another clock
			for _, x := range out {
				worst = max(worst, at-time.Duration(x.h.Timestamp)*time.Millisecond)
			}
		}
		if worst > paceHolds+every+paceStep || most > 400_000 {
			t.Errorf("every %v: one waited %v, %d bytes at most", every, worst, most)
		}
	}
}

// What can't go to a connection that is closed doesn't keep back what is for
// the next one.
func TestPacerOverTwoConnections(t *testing.T) {
	p, gone, there := &pacer{}, &numbers{err: io.ErrClosedPipe}, &numbers{}
	p.bps.Store(1_500_000)
	b := make([]byte, 1200)
	for range 8 {
		_, _ = pacedWriter{gone, p}.WriteRTP(&rtp.Header{}, b)
	}
	for range 60 {
		if _, err := (pacedWriter{there, p}).WriteRTP(&rtp.Header{}, b); err != nil {
			t.Fatal("told of the other's end:", err)
		}
	}
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		there.mu.Lock()
		n := len(there.went)
		there.mu.Unlock()
		if n == 60 {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("%d of 60 went", n)
		}
	}
}

func TestPacerKeepsTheOrder(t *testing.T) {
	p, to := &pacer{}, &numbers{}
	p.bps.Store(20_000_000)
	w := pacedWriter{to, p}
	b := make([]byte, 1200)
	const all = 600
	for n := range all {
		binary.BigEndian.PutUint16(b, uint16(n)) // the one buffer there is
		if _, err := w.WriteRTP(&rtp.Header{SequenceNumber: uint16(n)}, b); err != nil {
			t.Fatal(err)
		}
		if n%7 == 0 {
			time.Sleep(time.Millisecond)
		}
	}
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		p.mu.Lock()
		runs := p.runs
		p.mu.Unlock()
		if !runs {
			break
		}
		if time.Now().After(end) {
			t.Fatal("it never ends")
		}
	}
	to.mu.Lock()
	if len(to.went) != all {
		t.Fatalf("%d of %d went", len(to.went), all)
	}
	for n, got := range to.went {
		if got != n<<16|n {
			t.Fatalf("number %d is %#x", n, got)
		}
	}
	to.err = io.ErrClosedPipe
	to.mu.Unlock()
	_, _ = w.WriteRTP(&rtp.Header{}, b)
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := w.WriteRTP(&rtp.Header{}, b); errors.Is(err, io.ErrClosedPipe) {
			break
		}
		if time.Now().After(end) {
			t.Fatal("nobody hears that the connection is closed")
		}
	}
}
