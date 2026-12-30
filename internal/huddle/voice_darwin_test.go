//go:build darwin && cgo

package huddle

import (
	"math"
	"math/rand/v2"
	"os"
	"sync"
	"testing"
	"time"
)

// What the speakers play comes back through the microphone, and mustn't
// reach the others. It needs a computer whose output is wired to its input
// (CLACK_ECHO_TEST=1), and never listens to a real microphone.
func TestEchoIsTakenOut(t *testing.T) {
	if os.Getenv("CLACK_ECHO_TEST") == "" {
		t.Skip("needs the output wired to the input")
	}
	var mu sync.Mutex
	var in []int16
	capture := func(pcm []int16) { mu.Lock(); in = append(in, pcm...); mu.Unlock() }
	loud := func(tail time.Duration) float64 {
		mu.Lock()
		defer mu.Unlock()
		if n := int(tail.Seconds() * sampleRate); len(in) > n {
			in = in[len(in)-n:]
		}
		l := float64(decibels(level(in)))
		t.Logf("%d samples heard at %.0f dB", len(in), l)
		in = nil
		return l
	}
	// words: noise without its highs, coming and going
	speech := func() func([]int16) {
		n, low := 0, 0.0
		return func(out []int16) {
			for i := 0; i < len(out); i += playChannels {
				env := math.Max(0, math.Sin(2*math.Pi*1.7*float64(n)/sampleRate))
				low += .2 * (rand.Float64()*2 - 1 - low)
				v := int16(16000 * env * low)
				out[i], out[i+1] = v, v
				n++
			}
		}
	}
	quiet := func(out []int16) { clear(out) }

	raw, err := openMalgo(t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	if err := raw.Start(capture, speech()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * time.Second)
	raw.Close()
	echo := loud(2 * time.Second)
	if echo < -40 {
		t.Fatal("the output isn't wired to the input")
	}

	u, err := openVoiceDevice(func() {})
	if err != nil {
		t.Fatal(err)
	}
	if err := u.Start(capture, speech()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(7 * time.Second)
	u.Close()
	left := loud(3 * time.Second)
	t.Logf("the echo went from %.0f dB to %.0f", echo, left)
	if left > echo-20 {
		t.Errorf("only %.0f dB of the echo were taken out", echo-left)
	}

	// the same unit doing nothing hears it all: the microphone works
	t.Setenv("CLACK_ECHO_BYPASS", "1")
	u, _ = openVoiceDevice(func() {})
	if err := u.Start(capture, speech()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(4 * time.Second)
	u.Close()
	if l := loud(2 * time.Second); l < -45 {
		t.Errorf("bypassed, it hears %.0f dB", l)
	}
	os.Unsetenv("CLACK_ECHO_BYPASS")

	// somebody talking here: what they say comes in by the microphone's
	// device, and the unit plays to another one
	outs, _ := listMalgo(false)
	pick := func(name string) string {
		for _, d := range outs {
			if d.Name == name {
				return d.ID
			}
		}
		t.Fatalf("no %s in %v", name, outs)
		return ""
	}
	room, away := pick("BlackHole 2ch"), pick("BlackHole 16ch")
	for _, there := range []bool{false, true} {
		SelectAudioDevices(room, room)
		other, err := openMalgo(t.Logf)
		if err != nil {
			t.Fatal(err)
		}
		if err := other.Start(nil, speech()); err != nil {
			t.Fatal(err)
		}
		SelectAudioDevices(room, away)
		u, _ = openVoiceDevice(func() {})
		says := quiet
		if there {
			says = speech()
		}
		if err := u.Start(capture, says); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Second)
		near := loud(3 * time.Second)
		other.Close()
		u.Close()
		t.Logf("a voice of %.0f dB in the room is heard at %.0f (they talk too: %v)", echo, near, there)
		if near < echo-15 {
			t.Errorf("the voice is lost: %.0f dB", near)
		}
	}
}

// Nothing the sound card's thread hears is lost while the goroutine that takes
// it is late, and close ends it.
func TestMicRing(t *testing.T) {
	r := newMicRing()
	got, slow := []int16{}, true
	go r.run(func(pcm []int16) {
		if slow {
			slow = false
			time.Sleep(300 * time.Millisecond)
		}
		got = append(got, pcm...)
	})
	const n = 480 * 300 // more than twice around
	for v := 0; v < n; v += 480 {
		pcm := make([]int16, 480)
		for i := range pcm {
			pcm[i] = int16(v + i)
		}
		r.write(pcm)
		time.Sleep(2 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	r.close()
	if len(got) != n {
		t.Fatalf("%d samples of %d", len(got), n)
	}
	for i, v := range got {
		if v != int16(i) {
			t.Fatalf("sample %d is %d", i, v)
		}
	}
}

// What the speakers take is all of it and in order, also after there was too
// little; and more is kept ahead from then on.
func TestPlayRing(t *testing.T) {
	r := newPlayRing()
	n := int16(0)
	go r.run(func(st []int16) {
		for i := range st {
			n++
			st[i] = n
		}
	}, 2)
	time.Sleep(50 * time.Millisecond)
	out, want := make([]int16, 480*2), int16(0)
	for i := range 100 {
		if i == 50 { // more than there is
			all := make([]int16, 4*playAhead)
			for _, v := range all[:r.take(all)] {
				if want++; v != want {
					t.Fatalf("%d in place of %d", v, want)
				}
			}
		}
		for _, v := range out[:r.take(out)] {
			if want++; v != want {
				t.Fatalf("%d in place of %d", v, want)
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if most := r.ahead.Load(); most <= playAhead || most > playMost {
		t.Errorf("%d samples are kept ahead after there were too few", most)
	}
	r.close()
}
