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

// It may run down to nothing right when the next comes: nothing is missing then,
// and nothing is turned down. When something is, it ends without a click.
func TestPlayBufferRunsOut(t *testing.T) {
	voice, n := make([]int16, frameSamples*playChannels), 0
	next := func() []int16 {
		for i := range frameSamples {
			v := int16(6000 * math.Sin(2*math.Pi*300*float64(n)/sampleRate))
			voice[2*i], voice[2*i+1] = v, v
			n++
		}
		return voice
	}
	p, out := &playBuffer{}, make([]int16, 10*playMs)
	p.push(next())
	p.push(next())
	var all []int16
	pull := func() {
		p.pull(out)
		all = append(all, out...)
	}
	for range 50 {
		for range 4 {
			pull()
		}
		p.push(next())
		p.push(next())
	}
	for i := range len(all) / 2 {
		if want := int16(6000 * math.Sin(2*math.Pi*300*float64(i)/sampleRate)); all[2*i] != want {
			t.Fatalf("sample %d is %d, not %d", i, all[2*i], want)
		}
	}
	for range 5 { // four of it are there
		pull()
	}
	for i := 2; i < len(all); i++ {
		if d := int(all[i]) - int(all[i-2]); d > 400 || d < -400 {
			t.Fatalf("a click at %d of %d: %d", i, len(all), d)
		}
	}
	if all[len(all)-1] != 0 || p.primed {
		t.Error("it goes on")
	}
	p.loses() // from then on there is room for one that comes with the next
	p.push(next())
	p.push(next())
	if p.primed {
		t.Error("40 ms are enough")
	}
	if p.push(next()); !p.primed {
		t.Error("60 ms aren't")
	}
}

// One packet lost now and then doesn't have it later and later.
func TestLossesDontAddUp(t *testing.T) {
	voice, out := make([]int16, frameSamples*playChannels), make([]int16, 10*playMs)
	for i := range voice {
		voice[i] = 6000
	}
	p, most := &playBuffer{}, 0
	p.push(voice)
	p.push(voice)
	for n := range 30 * 60 * 50 { // half an hour
		p.push(voice)
		if n%1600 == 1599 {
			p.loses()
		}
		p.pull(out)
		p.pull(out)
		most = max(most, len(p.buf)/playMs)
	}
	if most > 60 {
		t.Errorf("%d ms ahead", most)
	}
}

// What is drawn out, or cut short, goes on without a click, and as the voice did.
func TestLongerAndShorter(t *testing.T) {
	for _, hz := range []float64{90, 137, 220, 440, 1000} {
		pcm := make([]int16, frameSamples*playChannels)
		for i := range frameSamples {
			pcm[2*i] = int16(8000 * math.Sin(2*math.Pi*hz*float64(i)/sampleRate))
			pcm[2*i+1] = pcm[2*i] / 2
		}
		for name, out := range map[string][]int16{"longer": longer(pcm, 10*playMs), "shorter": shorter(pcm, 10*playMs)} {
			if by := abs(len(out) - len(pcm)); by < 2*playMs || by > 10*playMs || by%2 != 0 || (len(out) > len(pcm)) != (name == "longer") {
				t.Fatalf("%.0f Hz: %s by %d", hz, name, by)
			}
			if out[len(out)-2] != pcm[len(pcm)-2] || out[0] != pcm[0] {
				t.Errorf("%.0f Hz, %s: it begins or ends otherwise", hz, name)
			}
			steepest, low := 0, 32767
			for i := 2; i < len(pcm); i++ {
				steepest = max(steepest, abs(int(pcm[i])-int(pcm[i-2])))
			}
			for i := 2; i < len(out); i++ {
				if d := abs(int(out[i]) - int(out[i-2])); d > steepest*3/2+2 {
					t.Errorf("%.0f Hz, %s: a click of %d at %d", hz, name, d, i)
					break
				}
			}
			if hz < 200 {
				continue // less than a wave in the seam's reach
			}
			for i, n := 0, int(sampleRate/hz)*2; i+n <= len(out); i += n / 2 { // each wave is as high
				top := 0
				for _, v := range out[i : i+n] {
					top = max(top, int(v))
				}
				low = min(low, top)
			}
			if low < 7600 {
				t.Errorf("%.0f Hz, %s: a wave of only %d", hz, name, low)
			}
		}
	}
	longer(make([]int16, 4*fadeLen), 2) // silence, and the shortest there is
	shorter(make([]int16, 4*fadeLen), 2*fadeLen)
}

func abs(n int) int { return max(n, -n) }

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
		defer func() {
			s.changeMu.Lock()
			s.changeAt = time.Now().Add(time.Hour) // as if one was told just now
			s.changeMu.Unlock()
		}()
		select {
		case what := <-told:
			return what
		case <-time.After(5 * time.Second):
			return "nothing"
		}
	}
	s.pictured() // at once
	if got := next(); got != "picture" {
		t.Error(got)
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
	s.changed()
	s.changeMu.Lock()
	s.changeMore = false // the timer Close was too late to stop took it
	s.changeMu.Unlock()
	if got := next(); got != "change" {
		t.Error(got)
	}
	if len(told) > 0 {
		t.Error("told twice")
	}
}

func TestPictureIsShownAtOnce(t *testing.T) {
	for _, c := range []struct {
		more  bool
		since time.Duration
		want  time.Duration
	}{{false, time.Second, 0}, {false, ms(33), 0}, {false, ms(10), ms(23)}, {false, -time.Second, ms(33)}, {true, time.Second, ms(33)}} {
		if w := changeWait(c.more, c.since); w != c.want {
			t.Errorf("a change (more than a picture: %v) %v after the last is told after %v", c.more, c.since, w)
		}
	}
}
