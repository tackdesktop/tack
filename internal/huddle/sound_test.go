package huddle

import (
	"math"
	"testing"
	"time"

	"github.com/pion/rtcp"
)

// After everything came at once the sound isn't late for the rest of the
// call: the pauses go, and nothing else does.
func TestPlayBufferComesBack(t *testing.T) {
	p := &playBuffer{}
	voice, pause, out := make([]int16, frameSamples*playChannels), make([]int16, frameSamples*playChannels), make([]int16, frameSamples*playChannels)
	for i := range voice {
		voice[i] = int16(6000 * math.Sin(2*math.Pi*440*float64(i/2)/sampleRate))
	}
	for range 3 {
		p.push(voice)
	}
	for range 10 { // 200 ms of the network standing still, then all of it
		p.push(voice)
	}
	ahead := func() int { return len(p.buf) / playMs }
	if ahead() < 200 {
		t.Fatalf("only %d ms ahead", ahead())
	}
	for n := range 500 { // ten seconds: a word, a pause
		if n%50 < 25 {
			p.push(voice)
		} else {
			p.push(pause)
		}
		p.pull(out)
	}
	if a := ahead(); a > 80 || a < 20 {
		t.Errorf("%d ms ahead ten seconds later", a)
	}
}

// Without any pause a short delay stays, and a long one doesn't.
func TestPlayBufferWithoutPauses(t *testing.T) {
	voice, out := make([]int16, frameSamples*playChannels), make([]int16, frameSamples*playChannels)
	for i := range voice {
		voice[i] = 6000
	}
	for _, c := range []struct{ start, most, least int }{{5, 100, 90}, {20, 160, 60}} {
		p := &playBuffer{}
		for range c.start {
			p.push(voice)
		}
		for range 500 {
			p.push(voice)
			p.pull(out)
		}
		if a := len(p.buf) / playMs; a > c.most || a < c.least {
			t.Errorf("from %d ms: %d ms ahead ten seconds later", c.start*20, a)
		}
	}
}

// A word that starts loud is turned down before its first peak, not cut off
// at the top.
func TestLimiterDoesNotCut(t *testing.T) {
	for _, over := range []float64{3, 6, 12, 20} {
		a := &agc2{}
		a.reset()
		loud := 32767 * fromDB(over)
		cut, run, n := 0, 0, 0
		for f := range 60 {
			fr := make([]float32, apmFrame)
			for i := range fr {
				amp := 300.0
				if f%20 >= 10 {
					amp = loud
				}
				fr[i] = float32(amp * math.Sin(2*math.Pi*300*float64(n)/sampleRate))
				n++
			}
			a.limit(fr)
			for _, v := range fr {
				if math.Abs(float64(v)) < agcLimiterCeiling-.5 {
					run = 0
				} else if run++; run > 2 { // a peak only touches it
					cut++
				}
			}
		}
		if cut > 0 {
			t.Errorf("%.0f dB over: %d samples of %d cut off", over, cut, n)
		}
	}
}

func TestReports(t *testing.T) {
	s := &Session{}
	now := time.Now()
	s.reported(7, []rtcp.ReceptionReport{{SSRC: 8, FractionLost: 255, Jitter: 9999}, {SSRC: 7, FractionLost: 64, Jitter: 480, LastSenderReport: ntp32(now.Add(-500 * time.Millisecond)), Delay: 65536 * 4 / 10}}, now)
	if st := s.stats; st.theirLost != .25 || st.theirJitter != 10*time.Millisecond || (st.roundTrip-100*time.Millisecond).Abs() > time.Millisecond {
		t.Errorf("%+v", st)
	}
}

// A newer picture is told apart from a change: only the huddle's own window
// has something to draw then.
func TestPictureIsNoChange(t *testing.T) {
	told := make(chan string, 9)
	s := &Session{o: Options{OnChange: func() { told <- "change" }, OnPicture: func() { told <- "picture" }}}
	next := func() string {
		select {
		case what := <-told:
			return what
		case <-time.After(5 * time.Second):
			return "nothing"
		}
	}
	s.pictured()
	s.pictured()
	if got := next(); got != "picture" {
		t.Error(got)
	}
	s.pictured()
	s.changed()
	s.pictured()
	if got := next(); got != "change" {
		t.Error(got)
	}
	s.o.OnPicture = nil // nobody tells them apart
	s.pictured()
	if got := next(); got != "change" {
		t.Error(got)
	}
	if len(told) > 0 {
		t.Error("told twice")
	}
}
