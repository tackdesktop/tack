package huddle

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

// oneShot is a screen where nothing moves: one picture, at once.
type oneShot struct{ most atomic.Int64 }

func (c *oneShot) limit(pixels int) { c.most.Store(int64(pixels)) }
func (c *oneShot) Close()           {}
func (c *oneShot) Start(onFrame func(*CameraFrame), _ func([]int16), _ func(error)) error {
	f := &CameraFrame{At: time.Now()}
	ensureNV12(f, 640, 360)
	for i := range f.Y {
		f.Y[i] = byte(16 + i%200)
	}
	onFrame(f)
	clear(f.Y) // it is the capture's again
	return nil
}

// A screen that stands still is seen: its one picture came before the other
// side agreed to it.
func TestStillScreenIsSeen(t *testing.T) {
	s, l, _, p := lineCall(t)
	go p.speak(false)
	l.dial(t, p)
	l.turn = func(offer string) (string, error) { return p.answer(offer), nil }
	c := &oneShot{}
	s.o.OpenShare = func(ShareSource, bool, func(string, ...any)) (ScreenCapture, error) { return c, nil }
	s.StartShare(ShareSource{ID: "screen:1:0", Name: "Entire Screen"}, false)
	seen := func() int { p.mu.Lock(); defer p.mu.Unlock(); return p.pts["video/"+webrtc.MimeTypeH264] }
	waitFor(t, 10*time.Second, "the screen", func() bool { return seen() > 0 }, func() string { return s.ShareStatus().Err })
	n := seen()
	waitFor(t, 5*time.Second, "it again", func() bool { return seen() > n+2 }, func() string { return s.ShareStatus().Err })
	if c.most.Load() != linePixels {
		t.Errorf("the pictures have up to %d pixels", c.most.Load())
	}
	s.StopShare()
	waitFor(t, 5*time.Second, "the end", func() bool { return !s.ShareStatus().State.Sharing() }, func() string { return "" })
	time.Sleep(300 * time.Millisecond)
	n = seen()
	time.Sleep(500 * time.Millisecond)
	if more := seen() - n; more > 0 {
		t.Errorf("%d packets after it stopped", more)
	}
}

func TestStillShare(t *testing.T) {
	soon, later := stillSoon, stillLater
	stillSoon, stillLater = 5*time.Millisecond, 60*time.Millisecond
	defer func() { stillSoon, stillLater = soon, later }()
	var n, wrong atomic.Int64
	s := newStillShare(func(f *CameraFrame) {
		n.Add(1)
		if f.Y[0] != 99 || f.UV[len(f.UV)-1] != 7 || f.At.IsZero() {
			wrong.Add(1)
		}
	})
	f := &CameraFrame{W: 32, H: 16, YStride: 40, UVStride: 36, Y: make([]byte, 40*16), UV: make([]byte, 36*8), At: time.Now()}
	f.Y[0], f.UV[36*7+31] = 99, 7
	if s.frame(&CameraFrame{}); n.Load() != 0 {
		t.Error("an empty picture is sent")
	}
	s.frame(&CameraFrame{W: 32, H: 16, YStride: 32, UVStride: 32, Y: append([]byte{99}, make([]byte, 32*16)...), UV: append(make([]byte, 32*8-1), 7), At: f.At})
	waitFor(t, 5*time.Second, "it again", func() bool { return n.Load() > 5 }, func() string { return "" })
	s.stop()
	if at := n.Load(); wrong.Load() > 0 {
		t.Errorf("%d of %d pictures are others", wrong.Load(), at)
	}
	at := n.Load()
	s.frame(f)
	time.Sleep(100 * time.Millisecond)
	if n.Load() != at {
		t.Error("it goes on after the end")
	}
}
