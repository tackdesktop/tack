package huddle

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/huddle/avperm"
)

// cutOff is a microphone that gives zeros while off says so.
type cutOff struct {
	*madeUp
	off func() bool
}

func (d cutOff) Start(capture, playback func([]int16)) error {
	if capture == nil {
		return d.madeUp.Start(nil, playback)
	}
	return d.madeUp.Start(func(pcm []int16) {
		if d.off() {
			clear(pcm)
		}
		capture(pcm)
	}, playback)
}

// With the lid closed the laptop's own microphone gives zeros. Another one that
// hears stands in for it, in the huddle's menus too; with none, the viewer is
// told of the lid and not of a permission they gave.
func TestLidClosed(t *testing.T) {
	const laptop, dead, camera = "laptop", "dead", "camera"
	voice, plain, list, on, lid, own := openVoiceDevice, openDefaultDevice, listAudioDevices, openMicOn, lidClosed, laptopMic
	defer func() {
		openVoiceDevice, openDefaultDevice, listAudioDevices, openMicOn, lidClosed, laptopMic = voice, plain, list, on, lid, own
		SelectAudioDevices("", "")
		standIn(t.Logf)
	}()
	var closed atomic.Bool
	var mu sync.Mutex
	mics := []AudioDevice{{ID: laptop, Default: true}, {ID: dead}, {ID: camera}}
	hearing := func(id string) Device {
		return cutOff{&madeUp{500, make(chan struct{}), sync.Once{}}, func() bool { return id == dead || id == laptop && closed.Load() }}
	}
	now := func() Device {
		if id := MicInUse(); id != "" {
			return hearing(id)
		}
		return hearing(laptop)
	}
	openVoiceDevice = func(func()) (Device, error) { return now(), nil }
	openDefaultDevice = func(func(string, ...any)) (Device, error) { return now(), nil }
	openMicOn = func(id string, _ func(string, ...any)) (Device, error) { return hearing(id), nil }
	listAudioDevices = func(bool) ([]AudioDevice, error) {
		mu.Lock()
		defer mu.Unlock()
		return append([]AudioDevice(nil), mics...), nil
	}
	lidClosed = closed.Load
	laptopMic = func(d AudioDevice) bool { return d.ID == laptop }
	join := func() *Session {
		t.Helper()
		l := &scripted{do: make(chan func()), up: make(chan struct{})}
		s, err := Join(context.Background(), Options{Client: lineRooms{}, SelfID: "U1", Logf: t.Logf, Line: func(string) Line { return l },
			MicAccess: answer(avperm.Authorized, 0)}, "D1")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Leave)
		return s
	}

	s := join()
	waitMic(t, s, MicOK, 5*time.Second)
	if MicInUse() != "" {
		t.Errorf("with the lid open it uses %q", MicInUse())
	}
	closed.Store(true) // in the middle of the huddle
	for end := time.Now().Add(15 * time.Second); MicInUse() != camera; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the lid closed and it stays on %q", MicInUse())
		}
	}
	waitMic(t, s, MicOK, 5*time.Second)
	if s.noVoice.Load() {
		t.Error("the echo cancelling was given up for the lid")
	}
	if mic, _ := SelectedAudioDevices(); mic != "" {
		t.Errorf("the viewer's pick became %q", mic)
	}
	s.Leave()

	mu.Lock()
	mics = mics[:2]
	mu.Unlock()
	s = join()
	waitMic(t, s, MicLid, 10*time.Second)
	time.Sleep(micSilentAfter + time.Second)
	if st := s.State(); st.Mic != MicLid || !st.Mic.Problem() {
		t.Errorf("with no other microphone: %v", st.Mic)
	}
	closed.Store(false)
	s.RetryMic()
	waitMic(t, s, MicOK, 5*time.Second)
	if MicInUse() != "" {
		t.Errorf("with the lid open again it uses %q", MicInUse())
	}
}

// micsOnly counts the times it is opened as a microphone only.
type micsOnly struct {
	Device
	n *atomic.Int32
}

func (c micsOnly) Start(capture, playback func([]int16)) error {
	if playback == nil {
		c.n.Add(1)
	}
	return c.Device.Start(capture, playback)
}

// Under a closed lid too, a microphone that isn't the laptop's is left alone
// while the other side talks.
func TestQuietUnderTheLid(t *testing.T) {
	voice, plain, lid, own := openVoiceDevice, openDefaultDevice, lidClosed, laptopMic
	defer func() { openVoiceDevice, openDefaultDevice, lidClosed, laptopMic = voice, plain, lid, own }()
	var opened atomic.Int32
	openVoiceDevice = func(func()) (Device, error) { return &madeUp{0, make(chan struct{}), sync.Once{}}, nil }
	openDefaultDevice = func(func(string, ...any)) (Device, error) {
		return micsOnly{&madeUp{4, make(chan struct{}), sync.Once{}}, &opened}, nil
	}
	lidClosed, laptopMic = func() bool { return true }, func(AudioDevice) bool { return false }
	l := &scripted{do: make(chan func()), up: make(chan struct{})}
	s, err := Join(context.Background(), Options{Client: lineRooms{}, SelfID: "U1", Logf: t.Logf, Line: func(string) Line { return l },
		MicAccess: answer(avperm.Authorized, 0)}, "D1")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Leave()
	waitMic(t, s, MicOK, 5*time.Second)
	for end := time.Now().Add(2*micSilentAfter + time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		s.mu.Lock()
		s.stats.heardAt = time.Now()
		s.mu.Unlock()
	}
	if n := opened.Load(); n != 0 {
		t.Errorf("%d more were opened while they talked", n)
	}
	for end := time.Now().Add(10 * time.Second); opened.Load() == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("it isn't looked into once they are quiet")
		}
	}
}

// The laptop's own camera is under the lid: another one opens, even when it is
// the one picked. Alone, it is all there is.
func TestCameraUnderTheLid(t *testing.T) {
	list, lid := listCameras, lidClosed
	defer func() { listCameras, lidClosed = list, lid; SelectCamera("") }()
	closed := true
	lidClosed = func() bool { return closed }
	ds := []VideoDevice{{ID: "own", Covered: true}, {ID: "desk"}}
	listCameras = func() []VideoDevice { return ds }
	for _, picked := range []string{"", "own", "desk", "gone"} {
		SelectCamera(picked)
		if id := cameraToOpen(); id != "desk" {
			t.Errorf("picked %q: opens %q", picked, id)
		}
	}
	ds = ds[:1]
	SelectCamera("")
	if id := cameraToOpen(); id != "own" {
		t.Errorf("alone: opens %q", id)
	}
	closed = false
	if id := cameraToOpen(); id != "" {
		t.Errorf("with the lid open: opens %q, not the system's default", id)
	}
}
