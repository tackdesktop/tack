package huddle

import (
	"math"
	"testing"
	"time"

	"github.com/pion/rtp"
)

func newVoiceIn(t testing.TB) (*voiceIn, *playBuffer) {
	dec, err := newOpusDec()
	if err != nil {
		t.Fatal(err)
	}
	p := &playBuffer{}
	return &voiceIn{play: p, dec: dec, voice: func([]int16) {}, heard: func([]int16, *rtp.Packet) {}, bad: func(err error) { t.Error(err) }}, p
}

// What a minute of talk is like over networks of all kinds. Before voiceIn, 232
// frames were made up in "out of order" and as many thrown away, and all 155
// were in "loses 5%".
func TestVoiceOverNetworks(t *testing.T) {
	for name, most := range map[string]struct {
		dry, lost, madeUp int
		delay             time.Duration
	}{
		"cable":         {0, 0, 0, 45 * time.Millisecond},
		"wifi":          {100, 0, 0, 100 * time.Millisecond},
		"far wifi":      {120, 0, 0, 120 * time.Millisecond},
		"busy wifi":     {40, 0, 0, 110 * time.Millisecond},
		"out of order":  {20, 12, 6, 70 * time.Millisecond},
		"loses 5%":      {60, 170, 60, 70 * time.Millisecond}, // what is made up are pauses
		"one long stop": {600, 0, 0, 90 * time.Millisecond},
	} {
		v, p := newVoiceIn(t)
		h := overNetwork(t, name, ms(10), p, v.put, v.tick)
		t.Logf("%-14s dry %4d ms, lost %4d, made up %3d; %v ahead", name, h.dry, v.lost, v.lost-v.saved, h.delay)
		if h.dry > most.dry || v.lost > most.lost || v.lost-v.saved > most.madeUp || h.delay > most.delay {
			t.Errorf("%s: worse than %+v", name, most)
		}
	}
}

// Speakers that take much at a time leave less than they take: waiting for a
// packet then would leave them with nothing.
func TestVoiceOnSpeakersOfAllKinds(t *testing.T) {
	for _, step := range []float64{10, 18.7, 21.3, 32, 64} {
		v, p := newVoiceIn(t)
		h := overNetwork(t, "loses 5%", ms(step), p, v.put, v.tick)
		w, q := newVoiceIn(t) // one that never waits
		g := overNetwork(t, "loses 5%", ms(step), q, w.put, func(now time.Time) { w.tick(now.Add(voiceWaits)) })
		t.Logf("%4.1f ms at a time: %d holes, %v ahead; without waiting %d, %v", step, h.holes, h.delay, g.holes, g.delay)
		if h.holes > g.holes+1 || h.delay > g.delay+ms(15) {
			t.Errorf("%.1f ms at a time: waiting makes it worse", step)
		}
	}
}

// Teams' comfort noise has its numbers among the voice's: none of it is lost,
// and nothing is made up for it.
func TestNoiseIsNotLost(t *testing.T) {
	for _, red := range []bool{false, true} {
		v, p := newVoiceIn(t)
		voice, played := voicePackets(t), 0
		v.voice = func(pcm []int16) { played++ }
		t0 := time.Now()
		for n := range 40 {
			pkt := &rtp.Packet{Header: rtp.Header{SequenceNumber: uint16(65530 + n), Timestamp: uint32(n * frameSamples), PayloadType: 111}, Payload: voice[n]}
			codec := "audio/opus"
			switch noise := n >= 10 && n < 18; {
			case noise && red:
				pkt.PayloadType, pkt.Payload, codec = 97, []byte{13, 40}, mimeRed
			case noise:
				pkt.PayloadType, pkt.Payload, codec = 13, []byte{40}, ""
			}
			v.take(pkt, codec, isOpus, t0.Add(time.Duration(n)*20*time.Millisecond))
			p.pull(make([]int16, 20*playMs))
		}
		if v.lost != 0 || played != 32 {
			t.Errorf("twice %v: %d lost, and %d of 32 played", red, v.lost, played)
		}
	}
}

// The sound taken out of the next packet is the one that was lost, and what is
// made up is only like it.
func TestLostSoundIsFoundAgain(t *testing.T) {
	voice := voicePackets(t)
	whole, _ := newOpusDec()
	var is [][]int16
	for _, p := range voice {
		pcm, err := whole.decode(p)
		if err != nil {
			t.Fatal(err)
		}
		is = append(is, append([]int16(nil), pcm...))
	}
	off := func(from func(d *opusDec, n int) ([]int16, error)) float64 {
		var wrong, all float64
		for n := 20; n+1 < len(voice); n += 7 {
			if level(is[n]) < .02 || !doubled(voice[n+1]) {
				continue
			}
			d, _ := newOpusDec()
			for i := n - 20; i < n; i++ {
				_, _ = d.decode(voice[i])
			}
			pcm, err := from(d, n)
			if err != nil || len(pcm) != len(is[n]) {
				t.Fatal(len(pcm), err)
			}
			for i := range pcm {
				a, b := float64(is[n][i]), float64(pcm[i])
				wrong, all = wrong+(a-b)*(a-b), all+a*a
			}
		}
		return 10 * math.Log10(wrong/all)
	}
	found := off(func(d *opusDec, n int) ([]int16, error) { return d.missing(voice[n+1], frameSamples) })
	madeUp := off(func(d *opusDec, _ int) ([]int16, error) { return d.missing(nil, frameSamples) })
	loud, twice := 0, 0
	for n := range is[:len(is)-1] {
		if level(is[n]) > .02 {
			loud++
			twice += b2i(doubled(voice[n+1]))
		}
	}
	if twice < loud*95/100 {
		t.Errorf("of %d frames with a voice only %d come twice", loud, twice)
	}
	t.Logf("%d of %d frames with a voice come twice", twice, loud)
	t.Logf("off by %.1f dB when found again, %.1f dB when made up", found, madeUp)
	if found > madeUp-3 {
		t.Error("what is found again is hardly closer")
	}
}

func TestVoiceInOrder(t *testing.T) {
	v, p := newVoiceIn(t)
	voice := voicePackets(t)
	t0 := time.Now()
	var order []uint16
	v.heard = func(_ []int16, pkt *rtp.Packet) { order = append(order, pkt.SequenceNumber) }
	put := func(n int, at time.Duration) {
		v.put(&rtp.Packet{Header: rtp.Header{SequenceNumber: uint16(n), Timestamp: uint32(n * frameSamples)}, Payload: voice[n%len(voice)]}, t0.Add(at))
	}
	want := func(when string, w ...uint16) {
		t.Helper()
		if len(order) != len(w) {
			t.Fatalf("%s: %v, not %v", when, order, w)
		}
		for i := range w {
			if order[i] != w[i] {
				t.Fatalf("%s: %v, not %v", when, order, w)
			}
		}
	}
	put(65534, 0)
	put(65535, ms(20))
	put(1, ms(40)) // 0 is late
	put(1, ms(41)) // and this one came twice
	put(2, ms(45))
	want("one is waited for", 65534, 65535)
	put(0, ms(50))
	want("it came", 65534, 65535, 0, 1, 2)
	put(65535, ms(51)) // long played
	want("one that is over", 65534, 65535, 0, 1, 2)
	order = nil
	put(4, ms(60))
	want("another is waited for")
	for left, _ := p.ahead(); left > voiceLeft; left, _ = p.ahead() { // nearly nothing left to play
		p.pull(make([]int16, 5*playMs))
	}
	v.tick(t0.Add(ms(65)))
	want("no time to wait", 4)
	put(3, ms(66))
	want("too late", 4)
	if v.lost != 1 {
		t.Errorf("%d lost", v.lost)
	}
	order = nil
	for n := 5; n < 12; n++ {
		put(n, ms(70))
	}
	put(13, ms(80))
	v.tick(t0.Add(ms(80) + voiceWaits - time.Millisecond))
	want("there is much to play", 5, 6, 7, 8, 9, 10, 11)
	v.tick(t0.Add(ms(80) + voiceWaits))
	want("not for ever", 5, 6, 7, 8, 9, 10, 11, 13)
	order = nil
	put(30000, ms(500)) // the other side began anew
	want("another beginning", 30000)
}
