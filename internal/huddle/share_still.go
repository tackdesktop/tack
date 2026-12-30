package huddle

import (
	"sync"
	"time"
)

// A screen where nothing moves gives one picture and then none. That one may
// come before the other side agreed to it, or be the one that got lost, and it
// is the coarse picture an encoder begins with: so the newest goes again a few
// times, which makes it sharp, and then now and then, for whoever comes late.
type stillShare struct {
	send func(*CameraFrame)

	mu    sync.Mutex
	last  CameraFrame // a copy
	n     int         // times it was sent again
	t     *time.Timer
	ended bool
}

// These are vars for tests.
var (
	stillSoon  = 200 * time.Millisecond // for the first stillMany
	stillLater = time.Second
)

const stillMany = 10

func newStillShare(send func(*CameraFrame)) *stillShare {
	s := &stillShare{send: send}
	s.t = time.AfterFunc(time.Hour, s.again)
	s.t.Stop()
	return s
}

// frame takes a new picture from the capture, which goes on owning f.
func (s *stillShare) frame(f *CameraFrame) {
	if f == nil || f.W < 16 || f.H < 16 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return
	}
	full, hd := f.FullRange, f.HD
	ensureNV12(&s.last, f.W, f.H)
	s.last.FullRange, s.last.HD = full, hd
	for y := range s.last.H {
		copy(s.last.Y[y*s.last.YStride:(y+1)*s.last.YStride], f.Y[y*f.YStride:])
	}
	for y := range s.last.H / 2 {
		copy(s.last.UV[y*s.last.UVStride:(y+1)*s.last.UVStride], f.UV[y*f.UVStride:])
	}
	s.n = 0
	s.send(f)
	s.t.Reset(stillSoon)
}

func (s *stillShare) again() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return
	}
	s.last.At = time.Now()
	s.send(&s.last)
	next := stillSoon
	if s.n++; s.n >= stillMany {
		next = stillLater
	}
	s.t.Reset(next)
}

func (s *stillShare) stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ended = true
	s.t.Stop()
	s.last = CameraFrame{}
}
