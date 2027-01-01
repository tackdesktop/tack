package huddle

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Preview is the join preview's devices before a huddle (Slack's
// HuddleInviteWindowWithPreview: useJoinPreviewCameraUI's camera preview,
// useJoinPreviewMic and the mic level that lights the talking pill). It
// opens the microphone and, on request, the camera, with the same
// permission flow as a Session, and sends nothing anywhere. Its methods
// are safe for concurrent use and never block on the devices.
type Preview struct {
	o      Options
	ctx    context.Context
	cancel context.CancelFunc

	mu      sync.Mutex
	mic     MicStatus
	micErr  string
	micDev  Device
	level   float64 // the last 250 ms's RMS, 0..1
	levelAt time.Time
	camWant bool
	camGen  uint64
	camSt   CameraStatus
	cam     Camera
	camID   string // the one to open; "" is the picked one
	closed  bool

	rests   time.Duration // how long it goes on unseen; 0 is for good
	askedAt time.Time     // the last Frame
	resting bool

	preview selfPreview
	fx      videoFX // the background effect (Slack's join preview applies it too)
}

// StartPreview opens the preview's microphone (Options.Device,
// Options.MicAccess/OpenAudio, or the default one) and, if camera, the
// camera. OnChange runs (coalesced by the caller) when something changed.
func StartPreview(o Options, camera bool) *Preview {
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	p := &Preview{o: o, mic: MicStarting}
	p.fx.set(o.VideoEffect)
	p.ctx, p.cancel = context.WithCancel(context.Background())
	go p.openMic()
	if camera {
		p.SetCamera(true)
	}
	return p
}

// unseenFor is how long a camera preview goes on with nobody looking.
var unseenFor = 3 * time.Second

// StartCameraPreview opens only the camera called id, whichever is picked, with o's
// effect on it: what you would look like before turning it on. It is on only while
// its picture is being looked at.
func StartCameraPreview(o Options, id string) *Preview {
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	p := &Preview{o: o, camID: id, rests: unseenFor}
	p.fx.set(o.VideoEffect)
	p.ctx, p.cancel = context.WithCancel(context.Background())
	p.SetCamera(true)
	return p
}

func (p *Preview) changed() {
	if p.o.OnChange != nil {
		p.o.OnChange()
	}
}

func (p *Preview) openMic() {
	var dev Device
	var err error
	switch {
	case p.o.Device != nil:
		dev = p.o.Device
	default:
		access := p.o.MicAccess
		if access != nil {
			var st MicStatus
			select {
			case s := <-access():
				st = micFromPerm(s)
			case <-p.ctx.Done():
				return
			}
			if st != MicOK {
				p.setMic(st, "", nil)
				return
			}
		}
		open := p.o.OpenAudio
		if open == nil {
			if open = openDefaultDevice; open != nil {
				standIn(p.o.Logf)
			}
		}
		if open == nil {
			p.setMic(MicFailed, "this build has no audio support", nil)
			return
		}
		dev, err = open(p.o.Logf)
	}
	if err == nil && dev == nil {
		err = errors.New("no microphone")
	}
	if err == nil {
		err = dev.Start(p.capture, nil)
	}
	if err != nil {
		if dev != nil {
			dev.Close()
		}
		p.setMic(MicFailed, err.Error(), nil)
		return
	}
	p.setMic(MicOK, "", dev)
}

func (p *Preview) setMic(st MicStatus, why string, dev Device) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		if dev != nil {
			dev.Close()
		}
		return
	}
	p.mic, p.micErr, p.micDev = st, why, dev
	p.mu.Unlock()
	p.changed()
}

// capture keeps a 250 ms level (Slack throttles the level subscription to
// 250 ms, leading and trailing).
func (p *Preview) capture(pcm []int16) {
	lv := level(pcm)
	now := time.Now()
	p.mu.Lock()
	old := p.level
	if now.Sub(p.levelAt) > 250*time.Millisecond {
		p.level, p.levelAt = lv, now
	} else {
		p.level = max(p.level, lv)
	}
	changed := (old > speakingLevel) != (p.level > speakingLevel)
	p.mu.Unlock()
	if changed {
		p.changed()
	}
}

// speakingLevel is the RMS over which you count as talking (the session's
// SpokeAt threshold).
const speakingLevel = 0.02

// Mic is the microphone's status (MicOK once it delivers).
func (p *Preview) Mic() (MicStatus, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.mic, p.micErr
}

// Level is the microphone's recent RMS, 0..1.
func (p *Preview) Level() float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	if time.Since(p.levelAt) > time.Second {
		return 0
	}
	return p.level
}

// Talking is Slack's talking pill and border: the level is above zero
// (getLevel > 0) on a live microphone.
func (p *Preview) Talking() bool { return p.Level() > speakingLevel }

// SetCamera turns the preview camera on or off; it returns at once.
func (p *Preview) SetCamera(on bool) {
	p.mu.Lock()
	if on && (p.closed || p.cam != nil) {
		p.mu.Unlock()
		return
	}
	p.camWant, p.resting = on, false
	p.camGen++
	gen := p.camGen
	cam := p.cam
	if on {
		p.camSt = CameraStatus{State: CameraStarting}
	} else {
		p.camSt, p.cam = CameraStatus{}, nil
		p.preview.clear()
	}
	p.mu.Unlock()
	if cam != nil {
		cam.Close()
	}
	p.changed()
	if on {
		go p.openCamera(gen)
	}
}

func (p *Preview) openCamera(gen uint64) {
	c, err := openCameraWith(p.ctx, p.o, p.o.Logf)
	current := func() bool { return gen == p.camGen && !p.closed } // under mu
	p.mu.Lock()
	if !current() {
		p.mu.Unlock()
		if c != nil {
			c.Close()
		}
		return
	}
	if err == nil {
		p.cam, p.askedAt = c, time.Now()
		p.preview.start()
	}
	p.mu.Unlock()
	if err == nil {
		if one, ok := c.(interface{ Pick(id string) }); ok && p.camID != "" {
			one.Pick(p.camID)
		}
		from := openings.Add(1)
		err = c.Start(func(f *CameraFrame) { p.onFrame(gen, from, f) })
	}
	p.mu.Lock()
	if !current() {
		p.mu.Unlock()
		return // whoever turned it off closed it
	}
	p.camSt = CameraStatus{State: CameraOn}
	if err != nil {
		p.camSt = CameraStatus{State: CameraFailed, Err: err.Error()}
		switch {
		case errors.Is(err, ErrCameraUnsupported):
			p.camSt.State = CameraUnsupported
		case errors.Is(err, errCameraDenied):
			p.camSt.State = CameraDenied
		}
		p.cam, p.camWant = nil, false
		p.preview.clear()
	}
	p.mu.Unlock()
	p.changed()
}

// onFrame runs on the camera's goroutine.
func (p *Preview) onFrame(gen, from uint64, f *CameraFrame) {
	p.mu.Lock()
	over := gen != p.camGen || p.closed
	unseen := p.rests > 0 && time.Since(p.askedAt) > p.rests
	p.mu.Unlock()
	if over || f == nil {
		return
	}
	if unseen {
		go p.rest(gen) // a camera isn't closed from its own goroutine
		return
	}
	if f.W >= 16 && f.H >= 16 {
		f.from = from
		p.fx.apply(f, p.o.Logf)
	}
	p.preview.offer(f, p.changed)
}

// rest turns the camera off while nobody looks at its picture: the window it was in
// may be hidden, or gone. The next Frame turns it on again.
func (p *Preview) rest(gen uint64) {
	p.mu.Lock()
	if gen != p.camGen || p.closed || time.Since(p.askedAt) <= p.rests { // or somebody looked just now
		p.mu.Unlock()
		return
	}
	cam := p.cam
	p.camGen++
	p.cam, p.resting, p.camSt = nil, true, CameraStatus{State: CameraStarting}
	p.preview.clear()
	p.mu.Unlock()
	if cam != nil {
		cam.Close()
	}
	p.changed() // a window that does draw it asks for the next
}

// Camera is the preview camera's status.
func (p *Preview) Camera() CameraStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.camSt
}

// Frame is the latest mirrored camera picture (Img nil while off).
func (p *Preview) Frame() VideoFrame {
	p.mu.Lock()
	p.askedAt = time.Now()
	wake := p.resting && !p.closed
	p.mu.Unlock()
	if wake {
		p.SetCamera(true)
	}
	return p.preview.latest()
}

// Close stops the devices. The Device passed in Options is the caller's
// (it may become the session's) and isn't closed.
func (p *Preview) Close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	mic, cam := p.micDev, p.cam
	p.micDev, p.cam = nil, nil
	p.preview.clear()
	p.mu.Unlock()
	p.cancel()
	if mic != nil && mic != p.o.Device {
		mic.Close()
	}
	if cam != nil {
		cam.Close()
	}
	p.fx.end()
}
