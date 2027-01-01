package huddle

import (
	"context"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/huddle/bgblur"
)

// slowDevice takes its time to start, and a Close finds nothing to close until it has,
// as the system's cameras and screen recordings do.
type slowDevice struct {
	*stillCamera
	starting chan struct{}
	wait     chan struct{}
	lit, off atomic.Bool
}

func newSlowDevice() *slowDevice {
	return &slowDevice{stillCamera: newStillCamera(320, 180), starting: make(chan struct{}, 1), wait: make(chan struct{})}
}

func (d *slowDevice) Start(on func(*CameraFrame)) error {
	d.starting <- struct{}{}
	<-d.wait
	d.lit.Store(true)
	return d.stillCamera.Start(on)
}

func (d *slowDevice) Close() {
	if d.lit.Load() && !d.off.Swap(true) {
		close(d.stop)
	}
}

type slowScreen struct{ *slowDevice }

func (d slowScreen) Start(on func(*CameraFrame), _ func([]int16), _ func(error)) error {
	return d.slowDevice.Start(on)
}

// A camera, or a screen's recording, that is still starting when whoever asked for it
// is gone doesn't stay on.
func TestClosedWhileStarting(t *testing.T) {
	check := func(t *testing.T, d *slowDevice, leave func()) {
		t.Helper()
		select {
		case <-d.starting:
		case <-time.After(5 * time.Second):
			t.Fatal("it never started")
		}
		gone := make(chan struct{})
		go func() { leave(); close(gone) }()
		select {
		case <-gone:
		case <-time.After(3 * time.Second): // Leave waits for it a little
			t.Log("still leaving")
		}
		close(d.wait)
		until(t, "it to be closed", d.off.Load)
		<-gone
	}
	t.Run("preview", func(t *testing.T) {
		d := newSlowDevice()
		p := StartCameraPreview(Options{OpenCamera: func(func(string, ...any)) (Camera, error) { return d, nil }}, "")
		check(t, d, p.Close)
	})
	t.Run("preview off", func(t *testing.T) {
		d := newSlowDevice()
		p := StartCameraPreview(Options{OpenCamera: func(func(string, ...any)) (Camera, error) { return d, nil }}, "")
		defer p.Close()
		check(t, d, func() { p.SetCamera(false) })
		if st := p.Camera().State; st != CameraOff {
			t.Errorf("the camera is %v", st)
		}
	})
	join := func(t *testing.T, o Options) *Session {
		clip, err := os.ReadFile("testdata/testsrc-320x180.h264")
		if err != nil {
			t.Fatal(err)
		}
		fk := NewFake(clip, t.Errorf)
		t.Cleanup(fk.Close)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		o.Client, o.SelfID, o.Device = fk.Caller(), fakeSelf, NewToneDevice(440)
		s, err := Join(ctx, o, "C0TEST")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Leave)
		waitFor(t, 5*time.Second, "connected", func() bool { return s.State().Phase == Connected }, func() string { return s.State().Phase.String() })
		return s
	}
	t.Run("huddle's camera", func(t *testing.T) {
		d := newSlowDevice()
		s := join(t, Options{OpenCamera: func(func(string, ...any)) (Camera, error) { return d, nil }})
		s.SetCamera(true)
		check(t, d, s.Leave)
	})
	t.Run("another camera", func(t *testing.T) {
		first, d := newSlowDevice(), newSlowDevice()
		close(first.wait)
		cams := make(chan Camera, 2)
		cams <- first
		cams <- d
		s := join(t, Options{OpenCamera: func(func(string, ...any)) (Camera, error) { return <-cams, nil }})
		s.SetCamera(true)
		until(t, "the first", func() bool { return s.State().Camera.State == CameraOn })
		s.SwitchCamera()
		check(t, d, s.Leave)
		if !first.off.Load() {
			t.Error("the first is still on")
		}
	})
	t.Run("screen", func(t *testing.T) {
		d := newSlowDevice()
		s := join(t, Options{OpenShare: func(ShareSource, bool, func(string, ...any)) (ScreenCapture, error) { return slowScreen{d}, nil }})
		s.StartShare(ShareSource{ID: shareSourceID(ShareScreen, 1)}, false)
		check(t, d, s.Leave)
	})
}

// Nobody looks at a preview in a window that was hidden or closed: its camera goes off,
// and on again when the window is back.
func TestPreviewUnseen(t *testing.T) {
	defer func(d time.Duration) { unseenFor = d }(unseenFor)
	unseenFor = 300 * time.Millisecond
	var open atomic.Int32
	var opened atomic.Int32
	var seen, told atomic.Bool // a picture, and then that there is none
	var p *Preview
	p = StartCameraPreview(Options{OpenCamera: func(func(string, ...any)) (Camera, error) {
		opened.Add(1)
		return &countedCamera{newStillCamera(320, 180), &open}, nil
	}, OnChange: func() {
		if seen.Load() && p.Camera().State == CameraStarting {
			told.Store(true)
		}
	}}, "")
	defer p.Close()
	until(t, "a picture", func() bool { return p.Frame().Img != nil })
	seen.Store(true)
	for end := time.Now().Add(2 * unseenFor); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		p.Frame()
	}
	p.rest(p.camGen) // it was about to, when somebody looked
	if open.Load() != 1 || opened.Load() != 1 {
		t.Fatalf("while looked at: %d open, opened %d times", open.Load(), opened.Load())
	}
	until(t, "it to rest", func() bool { return open.Load() == 0 })
	until(t, "the window to be told", told.Load)
	until(t, "a picture again", func() bool { return p.Frame().Img != nil && open.Load() == 1 })
	p.Close()
	until(t, "it off", func() bool { return open.Load() == 0 })
	p.Frame()
	time.Sleep(50 * time.Millisecond)
	if n := opened.Load(); n != 2 {
		t.Errorf("opened %d times", n)
	}
}

type countedCamera struct {
	*stillCamera
	open *atomic.Int32
}

func (c *countedCamera) Start(on func(*CameraFrame)) error {
	c.open.Add(1)
	return c.stillCamera.Start(on)
}
func (c *countedCamera) Close() { c.once.Do(func() { c.open.Add(-1); close(c.stop) }) }

// The first picture of another camera gets a mask of its own: the last one's would show
// the room where you no longer are.
func TestMaskIsTheCameras(t *testing.T) {
	img, _ := bgblur.SyntheticPerson(320, 180)
	still := &stillCamera{f: bgblur.FrameFromRGBA(img)}
	var fx videoFX
	fx.set(VideoEffectBlur)
	defer fx.end()
	give := func(from uint64) bool {
		f := still.frame()
		f.from = from
		fx.apply(f, t.Logf)
		return fx.fx.Segmented
	}
	give(1)
	kept := false
	for range 12 {
		kept = kept || !give(1)
	}
	if !kept {
		t.Fatal("every picture of one camera got a mask")
	}
	for from := uint64(2); from < 8; from++ {
		if give(from - 1); !give(from) {
			t.Fatalf("camera %d began with the mask of another", from)
		}
	}
}
