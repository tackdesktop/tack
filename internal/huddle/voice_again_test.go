package huddle

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/huddle/avperm"
)

// counted is a device that tells whether it is open.
type counted struct {
	*madeUp
	open *atomic.Int32
	once sync.Once
}

func (d *counted) Start(capture, playback func([]int16)) error {
	d.open.Add(1)
	return d.madeUp.Start(capture, playback)
}

func (d *counted) Close() { d.once.Do(func() { d.open.Add(-1) }); d.madeUp.Close() }

// Echo cancelling that doesn't open while a headset comes or goes: the plain
// microphone and speakers take over, both and alone, and it is tried again.
func TestVoiceComesBack(t *testing.T) {
	voice, plain, lid, again := openVoiceDevice, openDefaultDevice, lidClosed, voiceAgain
	defer func() { openVoiceDevice, openDefaultDevice, lidClosed, voiceAgain = voice, plain, lid, again }()
	lidClosed = func() bool { return false }
	voiceAgain = []time.Duration{1500 * time.Millisecond, 500 * time.Millisecond}
	var both, one atomic.Int32
	var broken atomic.Bool
	var moved atomic.Pointer[func()]
	openVoiceDevice = func(f func()) (Device, error) {
		if broken.Load() {
			return nil, errors.New("not now")
		}
		moved.Store(&f)
		return &counted{madeUp: &madeUp{500, make(chan struct{}), sync.Once{}}, open: &both}, nil
	}
	openDefaultDevice = func(func(string, ...any)) (Device, error) {
		return &counted{madeUp: &madeUp{500, make(chan struct{}), sync.Once{}}, open: &one}, nil
	}
	l := &scripted{do: make(chan func()), up: make(chan struct{})}
	s, err := Join(context.Background(), Options{Client: lineRooms{}, SelfID: "U1", Logf: t.Logf, Line: func(string) Line { return l },
		MicAccess: answer(avperm.Authorized, 0)}, "D1")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Leave()
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(6 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: %d opened as one, %d plain", what, both.Load(), one.Load())
			}
		}
	}
	until("at first", func() bool { return both.Load() == 1 && one.Load() == 0 })
	broken.Store(true)
	(*moved.Load())()
	until("while it doesn't open", func() bool { return both.Load() == 0 && one.Load() == 2 })
	broken.Store(false)
	until("once it opens again", func() bool { return both.Load() == 1 && one.Load() == 0 })
	if s.noVoice.Load() || s.State().Mic != MicOK {
		t.Errorf("given up %v, the microphone is %v", s.noVoice.Load(), s.State().Mic)
	}
}

// The plain microphone takes long to open, and echo cancelling is back before
// it: it must not take its place.
func TestVoiceStaysWhenThePlainOneIsLate(t *testing.T) {
	voice, plain, lid, again := openVoiceDevice, openDefaultDevice, lidClosed, voiceAgain
	defer func() { openVoiceDevice, openDefaultDevice, lidClosed, voiceAgain = voice, plain, lid, again }()
	lidClosed = func() bool { return false }
	voiceAgain = []time.Duration{300 * time.Millisecond}
	var both, one, tries atomic.Int32
	openVoiceDevice = func(func()) (Device, error) {
		if tries.Add(1) == 1 {
			return nil, errors.New("not now")
		}
		return &counted{madeUp: &madeUp{500, make(chan struct{}), sync.Once{}}, open: &both}, nil
	}
	openDefaultDevice = func(func(string, ...any)) (Device, error) {
		time.Sleep(1500 * time.Millisecond)
		return &counted{madeUp: &madeUp{500, make(chan struct{}), sync.Once{}}, open: &one}, nil
	}
	l := &scripted{do: make(chan func()), up: make(chan struct{})}
	s, err := Join(context.Background(), Options{Client: lineRooms{}, SelfID: "U1", Logf: t.Logf, Line: func(string) Line { return l },
		MicAccess: answer(avperm.Authorized, 0)}, "D1")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Leave()
	time.Sleep(4 * time.Second)
	s.mu.Lock()
	_, together := s.micDev.(*half)
	s.mu.Unlock()
	if !together || both.Load() != 1 || one.Load() != 0 || s.State().Mic != MicOK {
		t.Errorf("together %v; %d opened as one, %d plain; the microphone is %v", together, both.Load(), one.Load(), s.State().Mic)
	}
}

// broken is a device that opens and doesn't start, as the system's does.
type broken struct{}

func (broken) Start(_, _ func([]int16)) error { return errors.New("not now") }
func (broken) Close()                         {}

// Echo cancelling is tried again and fails while the plain microphone is still
// opening: that one is all there is, and has to be heard.
func TestMicStaysWhenAnotherTryFails(t *testing.T) {
	voice, plain, lid, again := openVoiceDevice, openDefaultDevice, lidClosed, voiceAgain
	defer func() { openVoiceDevice, openDefaultDevice, lidClosed, voiceAgain = voice, plain, lid, again }()
	lidClosed = func() bool { return false }
	voiceAgain = []time.Duration{300 * time.Millisecond}
	var tries atomic.Int32
	openVoiceDevice = func(func()) (Device, error) { tries.Add(1); return broken{}, nil }
	openDefaultDevice = func(func(string, ...any)) (Device, error) {
		time.Sleep(1200 * time.Millisecond)
		return &madeUp{500, make(chan struct{}), sync.Once{}}, nil
	}
	l := &scripted{do: make(chan func()), up: make(chan struct{})}
	s, err := Join(context.Background(), Options{Client: lineRooms{}, SelfID: "U1", Logf: t.Logf, Line: func(string) Line { return l },
		MicAccess: answer(avperm.Authorized, 0)}, "D1")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Leave()
	waitMic(t, s, MicOK, 6*time.Second)
	if tries.Load() < 2 {
		t.Errorf("echo cancelling was tried %d times", tries.Load())
	}
	for end := time.Now().Add(3 * time.Second); !s.mic.heard(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the microphone isn't heard")
		}
	}
}

// Without echo cancelling the plain devices are watched too, and both are
// opened again when one of them is gone. With it back that ends.
func TestPlainDevicesAreWatched(t *testing.T) {
	voice, plain, lid, again, watch := openVoiceDevice, openDefaultDevice, lidClosed, voiceAgain, watchAudio
	defer func() {
		openVoiceDevice, openDefaultDevice, lidClosed, voiceAgain, watchAudio = voice, plain, lid, again, watch
	}()
	lidClosed = func() bool { return false }
	voiceAgain = []time.Duration{2500 * time.Millisecond}
	var both, one, opened, watched atomic.Int32
	var broken atomic.Bool
	broken.Store(true)
	var moved atomic.Pointer[func()]
	openVoiceDevice = func(func()) (Device, error) {
		if broken.Load() {
			return nil, errors.New("not now")
		}
		return &counted{madeUp: &madeUp{500, make(chan struct{}), sync.Once{}}, open: &both}, nil
	}
	openDefaultDevice = func(func(string, ...any)) (Device, error) {
		opened.Add(1)
		return &counted{madeUp: &madeUp{500, make(chan struct{}), sync.Once{}}, open: &one}, nil
	}
	watchAudio = func(_, _ string, f func()) func() {
		watched.Add(1)
		moved.Store(&f)
		return func() { watched.Add(-1) }
	}
	l := &scripted{do: make(chan func()), up: make(chan struct{})}
	s, err := Join(context.Background(), Options{Client: lineRooms{}, SelfID: "U1", Logf: t.Logf, Line: func(string) Line { return l },
		MicAccess: answer(avperm.Authorized, 0)}, "D1")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Leave()
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(6 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: %d opened as one, %d plain, %d watched", what, both.Load(), one.Load(), watched.Load())
			}
		}
	}
	until("at first", func() bool { return one.Load() == 2 && watched.Load() == 1 })
	before := opened.Load()
	(*moved.Load())()
	until("one of them is gone", func() bool { return opened.Load() == before+2 && one.Load() == 2 && watched.Load() == 1 })
	broken.Store(false)
	until("echo cancelling is back", func() bool { return both.Load() == 1 && one.Load() == 0 && watched.Load() == 0 })
	broken.Store(true)
	s.openMic()
	until("and gone again", func() bool { return one.Load() == 2 && watched.Load() == 1 })
	s.Leave()
	until("the huddle is over", func() bool { return watched.Load() == 0 })
}
