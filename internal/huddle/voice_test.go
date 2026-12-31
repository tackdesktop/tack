package huddle

import (
	"context"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/huddle/avperm"
)

// madeUp is a device whose microphone gives noise as loud as amp.
type madeUp struct {
	amp  int
	stop chan struct{}
	once sync.Once
}

func (d *madeUp) Start(capture, playback func([]int16)) error {
	go func() {
		t := time.NewTicker(10 * time.Millisecond)
		defer t.Stop()
		in, out := make([]int16, sampleRate/100), make([]int16, sampleRate/100*playChannels)
		for {
			select {
			case <-d.stop:
				return
			case <-t.C:
			}
			if capture != nil {
				for i := range in {
					in[i] = int16(rand.IntN(2*d.amp+1) - d.amp)
				}
				capture(in)
			}
			if playback != nil {
				playback(out)
			}
		}
	}()
	return nil
}
func (d *madeUp) Close() { d.once.Do(func() { close(d.stop) }) }

// Echo cancelling that gives nothing while somebody talks is given up for the
// plain microphone. In a quiet room it stays, and nobody is warned.
func TestVoiceThatGivesNothing(t *testing.T) {
	voice, plain, lid := openVoiceDevice, openDefaultDevice, lidClosed
	defer func() { openVoiceDevice, openDefaultDevice, lidClosed = voice, plain, lid }()
	lidClosed = func() bool { return false } // whatever this computer's is
	for _, room := range []struct {
		amp     int
		gone    bool
		problem bool
	}{{6000, true, false}, {4, false, false}, {0, true, true}} {
		openVoiceDevice = func(func()) (Device, error) { return &madeUp{0, make(chan struct{}), sync.Once{}}, nil }
		openDefaultDevice = func(func(string, ...any)) (Device, error) {
			return &madeUp{room.amp, make(chan struct{}), sync.Once{}}, nil
		}
		l := &scripted{do: make(chan func()), up: make(chan struct{})}
		s, err := Join(context.Background(), Options{Client: lineRooms{}, SelfID: "U1", Logf: t.Logf, Line: func(string) Line { return l },
			MicAccess: func() <-chan avperm.Status {
				c := make(chan avperm.Status, 1)
				c <- avperm.Authorized
				return c
			}}, "D1")
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Second)
		for end := time.Now().Add(5 * time.Second); room.problem && !s.State().Mic.Problem() && time.Now().Before(end); {
			time.Sleep(50 * time.Millisecond)
		}
		if time.Sleep(300 * time.Millisecond); s.State().Mic.Problem() != room.problem { // and it stays
			t.Errorf("room at %d: the microphone is %v", room.amp, s.State().Mic)
		}
		_, together := func() (Device, bool) { s.mu.Lock(); defer s.mu.Unlock(); h, ok := s.micDev.(*half); return h, ok }()
		if s.noVoice.Load() != room.gone || together == room.gone {
			t.Errorf("room at %d: given up %v, together %v", room.amp, s.noVoice.Load(), together)
		}
		s.Leave()
	}
}

// A room that is just quiet has its microphone looked into less and less, and
// never while the other side talks.
func TestQuietRoomIsLeftAlone(t *testing.T) {
	var q quietMic
	var at []int
	start := time.Now()
	for s := 0; s <= 60; s++ {
		if q.due(start.Add(time.Duration(s)*time.Second), s < 5) {
			at = append(at, s)
		}
	}
	if want := []int{5, 8, 13, 23, 33, 43, 53}; !slices.Equal(at, want) {
		t.Errorf("looked into after %v s, not %v", at, want)
	}
}

// A huddle ends though part of it is slow to close.
func TestEndDoesNotWait(t *testing.T) {
	ended := make(chan error, 1)
	s := &Session{o: Options{OnEnd: func(err error) { ended <- err }, Logf: t.Logf}, doneCh: make(chan struct{}), cancel: func() {}}
	s.cam.encMu.Lock() // a picture that takes forever to pack
	defer s.cam.encMu.Unlock()
	go s.finish(nil)
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("it waits for the camera")
	}
}
