package huddle

import (
	"testing"
	"time"

	"github.com/pion/rtcp"
)

func TestRateFits(t *testing.T) {
	const least, most = 150_000, 1_000_000
	r, now := &rateFit{}, time.Now()
	say := func(n int, lost float64, trip time.Duration) (bps int) {
		for range n {
			now = now.Add(time.Second)
			bps = r.report(lost, trip, now, least, most)
		}
		return bps
	}
	if got := say(5, .01, 40*time.Millisecond); got != most {
		t.Errorf("a good way carries %d", got)
	}
	if got := say(1, .15, 40*time.Millisecond); got != most {
		t.Errorf("one bad report: %d", got)
	}
	if got := say(1, .15, 40*time.Millisecond); got != 850_000 {
		t.Errorf("two: %d", got)
	}
	if got := say(30, .15, 40*time.Millisecond); got != least {
		t.Errorf("a way that stays bad carries %d", got)
	}
	if got := say(3, .06, 40*time.Millisecond); got != least { // neither good nor bad
		t.Errorf("so and so: %d", got)
	}
	if got := say(12, 0, 40*time.Millisecond); got < least*14/10 || got > least*16/10 {
		t.Errorf("twelve seconds after it got better: %d", got)
	}
	if got := say(80, 0, 40*time.Millisecond); got != most {
		t.Errorf("a minute later: %d", got)
	}
	if got := say(2, 0, 500*time.Millisecond); got != 850_000 {
		t.Errorf("a queue that fills: %d", got)
	}
	if got := r.report(.5, 0, now.Add(time.Millisecond), least, most); got != 850_000 {
		t.Errorf("two reports at once count twice: %d", got)
	}
	if got := say(1, 0, 0); got > 425_000 || got < 424_000 { // the one just before was awful
		t.Errorf("half of it lost: %d", got)
	}
}

func TestCameraArea(t *testing.T) {
	const small, mid = 640 * 360, 960 * 540
	for _, c := range []struct{ bps, was, want int }{
		{1_000_000, camPixels, camPixels}, {700_000, camPixels, camPixels}, {690_000, camPixels, mid}, {340_000, camPixels, small},
		{800_000, mid, mid}, {910_000, mid, camPixels}, {340_000, mid, small}, {400_000, small, small}, {460_000, small, mid}, {1_000_000, small, camPixels},
	} {
		if got := cameraArea(c.bps, c.was); got != c.want {
			t.Errorf("%d bit/s from %d: %d pixels, not %d", c.bps, c.was, got, c.want)
		}
	}
}

// Reports of loss make the camera smaller, and only those about it.
func TestCameraYields(t *testing.T) {
	p := &h264Pub{what: "camera", fps: camFPS, bps: camBitrate, minBps: camMinBitrate}
	cam := NewTestCamera(1280, 720, 15).(*testCamera)
	n, first := 0, time.Now()
	send := func() [2]int {
		for range 3 {
			f := cam.render(n)
			f.At = first.Add(time.Duration(n) * time.Second / 15)
			n++
			p.sendTo(f, func([]byte, time.Duration) error { return nil }, t.Logf)
		}
		return p.encSize
	}
	report := func(ssrc uint32) {
		for range 40 {
			p.fit.at = time.Now().Add(-time.Second) // as if a second went by
			p.feedback([]rtcp.Packet{&rtcp.ReceiverReport{Reports: []rtcp.ReceptionReport{{SSRC: ssrc, FractionLost: 64}}}}, 7)
		}
	}
	whole := send()
	if whole == [2]int{} {
		t.Skip("no encoder here")
	}
	if report(8); p.rate() != camBitrate || send() != whole {
		t.Errorf("another stream's loss: %d bit/s", p.rate())
	}
	if report(7); p.rate() != camMinBitrate {
		t.Errorf("a quarter is lost, and it sends %d bit/s", p.rate())
	}
	if got := send(); got[0]*got[1] > 640*360 || got[0]*got[1] >= whole[0]*whole[1] && whole[0] > 640 {
		t.Errorf("it is still %v", got)
	}
	p.enc.Close()
}

// A way that always loses a little still gets its picture back.
func TestRateComesBackThroughSomeLoss(t *testing.T) {
	r, now := &rateFit{}, time.Now()
	say := func(n int, lost float64) (bps int) {
		for range n {
			now = now.Add(time.Second)
			bps = r.report(lost, 50*time.Millisecond, now, 150_000, 1_000_000)
		}
		return bps
	}
	say(2, .04)
	if low := say(40, .2); low != 150_000 {
		t.Fatalf("a bad spell: %d", low)
	}
	if got := say(240, .05); got < 700_000 {
		t.Errorf("four minutes later: %d", got)
	}
}

// A way that carries most of it, not all: the camera settles, and doesn't
// change its size again and again.
func TestCameraSettles(t *testing.T) {
	for _, room := range []int{400_000, 600_000, 850_000} {
		r, now, area, changes, sent := &rateFit{}, time.Now(), camPixels, 0, 0
		bps := 1_000_000
		for s := range 600 {
			now = now.Add(time.Second)
			lost := .01
			if bps > room {
				lost = .01 + float64(bps-room)/float64(bps)
			}
			bps = r.report(lost, 50*time.Millisecond, now, 150_000, 1_000_000)
			if a := cameraArea(bps, area); a != area {
				area = a
				changes++
			}
			if s >= 60 {
				sent += bps
			}
		}
		if changes > 16 {
			t.Errorf("room for %d: another size %d times in ten minutes", room, changes)
		}
		if mean := sent / 540; mean < room*6/10 || mean > room*11/10 {
			t.Errorf("room for %d: %d sent", room, mean)
		}
		t.Logf("room for %d: %d changes of size, %d sent", room, changes, sent/540)
	}
}
