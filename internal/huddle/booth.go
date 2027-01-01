package huddle

import (
	"context"
	"errors"
	"image"
	"runtime"
	"sync"
	"time"
)

// Booth is where a video clip's pictures come from: your camera, a screen or a
// window, or that with you in its corner, as Slack's recorder puts them together
// (StreamManager's render loop, boot-shared): the camera in a square of a fifth of the
// picture's height, rounded, 20px from the corner of a 1080-line picture.
//
// It shows them from the start and encodes them between Record and EndRecord. Its
// methods are safe for concurrent use and never wait for a device.
type Booth struct {
	o       Options
	ctx     context.Context
	cancel  context.CancelFunc
	fx      videoFX
	preview selfPreview
	wake    chan struct{}
	done    chan struct{}

	mu        sync.Mutex
	closed    bool
	cam       Camera
	camGen    uint64
	camSt     CameraStatus
	camPic    *CameraFrame // the newest, nobody writes to it
	camAt     time.Time
	screen    ScreenCapture
	screenGen uint64
	screenSt  ShareStatus
	hasScreen bool
	same      int // times a still screen was drawn again
	rec       *boothRec

	picMu     sync.Mutex  // drawing takes its time, and nobody asking how things are waits for it
	screenPic CameraFrame // a copy of the newest

	out CameraFrame // the loop's own
}

// BoothRecording is who takes what the booth records.
type BoothRecording struct {
	// Clock is how far the recording is, and false while it is paused.
	Clock func() (time.Duration, bool)
	// Size is called once, before the first picture, with the recording's size, whether
	// its colours are BT.709's, and that picture.
	Size func(w, h int, hd bool, first *image.RGBA)
	// Picture takes one encoded picture (Annex B).
	Picture func(au []byte, key bool, at time.Duration)
	// Failed says that nothing more comes.
	Failed func(error)
}

type boothRec struct {
	BoothRecording
	epoch time.Time

	mu      sync.Mutex // its own: EndRecord waits for the picture being encoded
	ended   bool
	enc     videoEncoder
	w, h    int
	hd      bool
	last    time.Duration
	lastKey time.Duration
	begun   bool
}

const (
	boothPixels    = 1920 * 1080
	boothFPS       = 30
	boothCamBps    = 2_500_000
	boothScreenBps = 3_000_000
	boothKeyEvery  = 2 * time.Second // what a player can jump to
	// a camera that gave nothing for this long isn't waited for
	boothStale = 200 * time.Millisecond
)

// VideoClipsSupported is whether this build has what records one: an encoder, and a
// camera or a screen. Only on macOS, the one where it was tried.
func VideoClipsSupported() bool {
	return runtime.GOOS == "darwin" && len(newHWEncoders) > 0 && (CameraSupported() || ShareSupported())
}

// OpenBooth makes a booth with nothing on. Of o it uses what the cameras, the screens
// and the background effect need, OnChange and Logf.
func OpenBooth(o Options) *Booth {
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	b := &Booth{o: o, wake: make(chan struct{}, 1), done: make(chan struct{})}
	b.preview.fps, b.preview.widest = boothFPS, 1280
	b.fx.set(o.VideoEffect)
	b.ctx, b.cancel = context.WithCancel(context.Background())
	b.preview.start()
	go b.run()
	return b
}

func (b *Booth) changed() {
	if b.o.OnChange != nil {
		b.o.OnChange()
	}
}

func (b *Booth) poke() {
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

// ---- the camera ----

// SetCamera turns the camera on or off.
func (b *Booth) SetCamera(on bool) {
	b.mu.Lock()
	if b.closed || on && b.camSt.State == CameraStarting || on && b.cam != nil {
		b.mu.Unlock()
		return
	}
	b.camGen++
	gen, old := b.camGen, b.cam
	b.cam, b.camPic, b.camSt = nil, nil, CameraStatus{}
	if on {
		b.camSt.State = CameraStarting
	}
	b.mu.Unlock()
	if old != nil {
		go old.Close() // the system takes a moment over it
	}
	b.poke()
	b.changed()
	if on {
		go b.openCamera(gen)
	}
}

// SwitchCamera opens the camera that is picked now, if one is on.
func (b *Booth) SwitchCamera() {
	b.mu.Lock()
	on := b.cam != nil || b.camSt.State == CameraStarting
	b.mu.Unlock()
	if on {
		b.SetCamera(false)
		b.SetCamera(true)
	}
}

func (b *Booth) openCamera(gen uint64) {
	c, err := openCameraWith(b.ctx, b.o, b.o.Logf)
	b.mu.Lock()
	if gen != b.camGen || b.closed {
		b.mu.Unlock()
		if c != nil {
			c.Close()
		}
		return
	}
	if err == nil {
		b.cam = c
	}
	b.mu.Unlock()
	if err == nil {
		from := openings.Add(1)
		err = c.Start(func(f *CameraFrame) { b.onCamera(gen, from, f) })
	}
	b.mu.Lock()
	if gen != b.camGen || b.closed {
		b.mu.Unlock()
		return // whoever turned it off closed it
	}
	b.camSt = CameraStatus{State: CameraOn}
	if err != nil {
		b.camSt = CameraStatus{State: CameraFailed, Err: err.Error()}
		switch {
		case errors.Is(err, ErrCameraUnsupported):
			b.camSt.State = CameraUnsupported
		case errors.Is(err, errCameraDenied):
			b.camSt.State = CameraDenied
		}
		b.cam = nil
		b.o.Logf("clip: camera: %v", err)
	}
	b.mu.Unlock()
	b.changed()
}

func (b *Booth) onCamera(gen, from uint64, f *CameraFrame) {
	if f == nil || f.W < 16 || f.H < 16 {
		return
	}
	b.mu.Lock()
	over := gen != b.camGen || b.closed
	b.mu.Unlock()
	if over {
		return
	}
	f.from = from
	b.fx.apply(f, b.o.Logf)
	b.mu.Lock()
	if gen == b.camGen && !b.closed {
		b.camPic, b.camAt = f, time.Now()
	}
	b.mu.Unlock()
	b.poke()
}

// Camera is the camera's status.
func (b *Booth) Camera() CameraStatus {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.camSt
}

// SetVideoEffect is the camera's background from now on.
func (b *Booth) SetVideoEffect(e VideoEffect) { b.fx.set(e) }

// VideoEffect is the camera's background.
func (b *Booth) VideoEffect() VideoEffect { return b.fx.get() }

// ---- the screen ----

// SetScreen captures src, in place of what it captured.
func (b *Booth) SetScreen(src ShareSource) { b.setScreen(&src) }

// StopScreen ends the capture.
func (b *Booth) StopScreen() { b.setScreen(nil) }

func (b *Booth) setScreen(src *ShareSource) {
	b.mu.Lock()
	if b.closed || src == nil && b.screenSt.State == ShareOff {
		b.mu.Unlock()
		return
	}
	b.screenGen++
	gen, old := b.screenGen, b.screen
	b.screen, b.hasScreen, b.screenSt = nil, false, ShareStatus{}
	if src != nil {
		b.screenSt = ShareStatus{State: ShareStarting, Source: *src}
		b.screenSt.Source.Thumb = nil
	}
	b.mu.Unlock()
	if old != nil {
		go old.Close()
	}
	b.poke()
	b.changed()
	if src != nil {
		go b.openScreen(gen, *src)
	}
}

func (b *Booth) openScreen(gen uint64, src ShareSource) {
	scr, err := findShareWith(b.o, src, false, b.o.Logf)
	if err == nil && scr == nil {
		err = ErrShareUnsupported
	}
	b.mu.Lock()
	if gen != b.screenGen || b.closed {
		b.mu.Unlock()
		if scr != nil {
			scr.Close()
		}
		return
	}
	if err == nil {
		if l, ok := scr.(interface{ limit(pixels int) }); ok {
			l.limit(boothPixels)
		}
		scr = &heldScreen{scr: scr}
		b.screen = scr
	}
	b.mu.Unlock()
	if err == nil {
		err = scr.Start(func(f *CameraFrame) { b.onScreen(gen, f) }, nil, func(err error) { go b.screenEnded(gen, err) })
	}
	b.mu.Lock()
	if gen != b.screenGen || b.closed {
		b.mu.Unlock()
		return
	}
	b.screenSt.State = ShareOn
	if err != nil {
		b.screenSt.State, b.screenSt.Err = shareFailure(err), err.Error()
		b.screen = nil
		b.o.Logf("clip: screen: %v", err)
	}
	b.mu.Unlock()
	b.poke()
	b.changed()
}

// screenEnded is a window that was closed, or a display that was unplugged.
func (b *Booth) screenEnded(gen uint64, err error) {
	b.mu.Lock()
	over := gen != b.screenGen
	b.mu.Unlock()
	if !over {
		b.o.Logf("clip: what was being recorded is gone: %v", err)
		b.StopScreen()
	}
}

// onScreen copies f: the capture goes on owning it.
func (b *Booth) onScreen(gen uint64, f *CameraFrame) {
	if f == nil || f.W < 16 || f.H < 16 {
		return
	}
	b.mu.Lock()
	over := gen != b.screenGen || b.closed
	b.mu.Unlock()
	if over {
		return
	}
	b.picMu.Lock()
	copyNV12(&b.screenPic, f)
	b.picMu.Unlock()
	b.mu.Lock()
	if gen == b.screenGen && !b.closed {
		b.hasScreen, b.same = true, 0
	}
	b.mu.Unlock()
	b.poke()
}

// Screen is the capture's status.
func (b *Booth) Screen() ShareStatus {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.screenSt
}

// ---- the pictures ----

// Frame is the newest picture, as the recording has it but for you alone, who see
// yourself as in a mirror. Img is nil with nothing on.
func (b *Booth) Frame() VideoFrame { return b.preview.latest() }

// Record starts encoding. Its first picture decides the size: the screen's, where there
// is one, else the camera's.
func (b *Booth) Record(r BoothRecording) {
	b.mu.Lock()
	old := b.rec
	b.rec = &boothRec{BoothRecording: r, epoch: time.Now()}
	b.same = 0
	b.mu.Unlock()
	if old != nil {
		old.end()
	}
	b.poke()
}

// EndRecord stops it. No picture comes after it returns.
func (b *Booth) EndRecord() {
	b.mu.Lock()
	r := b.rec
	b.rec = nil
	b.mu.Unlock()
	if r != nil {
		r.end()
	}
}

// Close turns everything off.
func (b *Booth) Close() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	cam, scr := b.cam, b.screen
	b.cam, b.screen, b.camPic, b.hasScreen = nil, nil, nil, false
	b.camSt, b.screenSt = CameraStatus{}, ShareStatus{}
	b.mu.Unlock()
	b.EndRecord()
	b.cancel()
	b.preview.clear()
	if cam != nil {
		cam.Close()
	}
	if scr != nil {
		scr.Close()
	}
	<-b.done
	b.fx.end()
}

// run draws a picture as each comes. The camera leads where it is on, and a screen's
// waits for its next: between them they would be twice as many. A screen where nothing
// moves is drawn again for the encoder to sharpen it, and for the recording to go on.
func (b *Booth) run() {
	defer close(b.done)
	again := time.NewTimer(time.Hour)
	defer again.Stop()
	for {
		timer := false
		select {
		case <-b.ctx.Done():
			return
		case <-b.wake:
		case <-again.C:
			timer = true
		}
		b.mu.Lock()
		camera := b.camPic != nil && time.Since(b.camAt) < boothStale
		screen := b.hasScreen
		wait := stillLater
		if b.same < stillMany {
			wait = stillSoon
		}
		if timer {
			b.same++
		}
		b.mu.Unlock()
		b.draw()
		if camera || !screen {
			wait = boothStale // the camera may stop without a word
		}
		again.Reset(wait)
	}
}
