package clip

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/huddle"
)

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("no %s", what)
		}
	}
}

// kit counts what is open of a studio's.
type kit struct {
	cam, scr, mic atomic.Int32
	denied        atomic.Bool // the screen can't be captured
	stuck         atomic.Bool // it doesn't say so until late has why
	late          chan error
}

func (k *kit) on() string {
	return fmt.Sprintf("%d cameras, %d screens, %d microphones", k.cam.Load(), k.scr.Load(), k.mic.Load())
}

const allOff = "0 cameras, 0 screens, 0 microphones"

// counted is a device from when it starts until it is closed.
type counted struct {
	n  *atomic.Int32
	on atomic.Bool
}

func (c *counted) began() { c.on.Store(true); c.n.Add(1) }
func (c *counted) ended() {
	if c.on.Swap(false) {
		c.n.Add(-1)
	}
}

type kitCamera struct {
	huddle.Camera
	counted
}

func (c *kitCamera) Start(f func(*huddle.CameraFrame)) error { c.began(); return c.Camera.Start(f) }
func (c *kitCamera) Close()                                  { c.Camera.Close(); c.ended() }

type kitScreen struct {
	huddle.ScreenCapture
	counted
	k *kit
}

func (c *kitScreen) Start(f func(*huddle.CameraFrame), a func([]int16), e func(error)) error {
	if c.k.stuck.Load() {
		return <-c.k.late
	}
	c.began()
	return c.ScreenCapture.Start(f, a, e)
}
func (c *kitScreen) Close() { c.ScreenCapture.Close(); c.ended() }

type kitMic struct {
	huddle.Device
	counted
}

func (c *kitMic) Start(in, out func([]int16)) error { c.began(); return c.Device.Start(in, out) }
func (c *kitMic) Close()                            { c.Device.Close(); c.ended() }

var kits = map[*VideoRecorder]*kit{}

// studio is a recorder whose camera, screen and microphone are made up. None of them may
// be on when the test ends.
func studio(t *testing.T, o VideoOptions) *VideoRecorder {
	t.Helper()
	if !huddle.VideoClipsSupported() {
		t.Skip("nothing encodes video here")
	}
	o.Booth.Logf = t.Logf
	k := &kit{late: make(chan error)}
	o.Booth.OpenCamera = func(func(string, ...any)) (huddle.Camera, error) {
		return &kitCamera{huddle.NewTestCamera(320, 180, 30), counted{n: &k.cam}}, nil
	}
	o.Booth.OpenShare = func(huddle.ShareSource, bool, func(string, ...any)) (huddle.ScreenCapture, error) {
		if k.denied.Load() {
			return nil, fmt.Errorf("%w: no", huddle.ErrShareDenied)
		}
		return &kitScreen{huddle.NewTestScreen(640, 400, 15, false), counted{n: &k.scr}, k}, nil
	}
	o.OpenMic = func() huddle.Device { return &kitMic{huddle.NewToneDevice(440), counted{n: &k.mic}} }
	if o.Second == 0 {
		o.Second = 20 * time.Millisecond
	}
	r := OpenVideo(o)
	kits[r] = k
	t.Cleanup(func() {
		r.Close()
		off(t, r, "closed")
		delete(kits, r)
	})
	return r
}

// off waits for nothing to be on.
func off(t *testing.T, r *VideoRecorder, when string) {
	t.Helper()
	k := kits[r]
	for end := time.Now().Add(5 * time.Second); k.on() != allOff; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%s, and there are %s on", when, k.on())
		}
	}
}

// atoms lists the boxes of an MP4, with their place and size.
func atoms(t *testing.T, b []byte) (kinds []string, at map[string][]byte) {
	t.Helper()
	at = map[string][]byte{}
	for off := 0; off < len(b); {
		n := int(binary.BigEndian.Uint32(b[off:]))
		if n < 8 || off+n > len(b) {
			t.Fatalf("a box of %d bytes at %d of %d", n, off, len(b))
		}
		k := string(b[off+4 : off+8])
		kinds, at[k] = append(kinds, k), b[off:off+n]
		off += n
	}
	return kinds, at
}

func TestVideoRecorder(t *testing.T) {
	var counts atomic.Int32
	r := studio(t, VideoOptions{Camera: true, Mic: true, PlayCount: func() { counts.Add(1) }})
	waitFor(t, "camera", r.Ready)
	waitFor(t, "sound", func() bool { return r.Level() > .3 })
	if r.Start(); r.State() == Framing {
		t.Fatal("it doesn't count")
	}
	waitFor(t, "recording", func() bool { return r.State() == Filming })
	if counts.Load() != 3 {
		t.Errorf("it sounded %d times", counts.Load())
	}
	time.Sleep(700 * time.Millisecond)
	r.Pause()
	at := r.Elapsed()
	time.Sleep(400 * time.Millisecond)
	if r.State() != Paused || r.Elapsed() != at {
		t.Errorf("paused: %v, %v then %v", r.State(), at, r.Elapsed())
	}
	r.Resume()
	r.Pick(&huddle.ShareSource{ID: "screen:1:0"})
	time.Sleep(700 * time.Millisecond)
	r.Stop()
	waitFor(t, "file", func() bool { return r.State() == Filmed })
	f, ok := r.File()
	if !ok || f.W != 320 || f.H != 180 || f.First == nil || !f.Screen || f.Mime != "video/mp4" || f.Duration < 1300*time.Millisecond || f.Duration > 5*time.Second {
		t.Fatalf("%v %dx%d, screen %v, %v", ok, f.W, f.H, f.Screen, f.Duration)
	}
	if r.Booth().Camera().State != huddle.CameraOff || r.Booth().Screen().State != huddle.ShareOff {
		t.Error("something is still on")
	}
	off(t, r, "recorded")
	kinds, at4 := atoms(t, f.Data)
	if strings.Join(kinds, " ") != "ftyp moov mdat" {
		t.Errorf("the file is %v", kinds)
	}
	if !bytes.Contains(at4["moov"], []byte("avc1")) {
		t.Error("no picture in it")
	}
	played(t, f.Data, f.Duration, true)
	if d, w, h, ok := Shape(f.Data); !ok || w != f.W || h != f.H || (d-f.Duration).Abs() > 60*time.Millisecond {
		t.Errorf("its index says %v, %dx%d; it is %v, %dx%d", d, w, h, f.Duration, f.W, f.H)
	}
	if Poster(f.Data) == nil || Poster(f.Data[1:]) != nil {
		t.Error("its first picture isn't kept, or is another's too")
	}

	// and another in its place
	r.Restart()
	if _, ok := r.File(); ok || r.State() != Framing || r.Elapsed() != 0 {
		t.Errorf("starting over: %v, %v", r.State(), r.Elapsed())
	}
	waitFor(t, "camera again", func() bool { return r.Booth().Camera().State == huddle.CameraOn })
	waitFor(t, "sound again", func() bool { return r.Level() > .3 })
}

// played has the system read the file as a player does.
func played(t *testing.T, data []byte, long time.Duration, sound bool) {
	t.Helper()
	tool, err := exec.LookPath("avmediainfo")
	if err != nil {
		return
	}
	name := filepath.Join(t.TempDir(), "clip.mp4")
	if err := os.WriteFile(name, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if to := os.Getenv("CLIP_KEEP"); to != "" {
		_ = os.WriteFile(filepath.Join(to, t.Name()+".mp4"), data, 0o600)
	}
	cmd := exec.Command(tool, name)
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	said := string(out)
	if err != nil || !strings.Contains(said, "H.264") && !strings.Contains(said, "avc1") {
		t.Fatalf("%v: %s", err, said)
	}
	if got := strings.Contains(said, "aac") || strings.Contains(said, "AAC"); got != sound {
		t.Errorf("sound %v, want %v, for %v: %s", got, sound, long, said)
	}
	if !strings.Contains(said, "with 0 error") {
		t.Errorf("%s", said)
	}
}

// Without a microphone there is no soundtrack; what ends by itself is a clip too.
func TestVideoEnds(t *testing.T) {
	r := studio(t, VideoOptions{TimeLimit: 600 * time.Millisecond})
	if r.Ready() {
		t.Error("ready with nothing on")
	}
	if r.Start(); r.State() != Framing {
		t.Error("it began with nothing to record")
	}
	r.Pick(&huddle.ShareSource{ID: "window:7:0"})
	if r.Booth().Screen().State != huddle.ShareOff {
		t.Error("it is captured before the countdown")
	}
	r.o.Second = time.Minute // it is stopped before it ends
	r.Start()
	if r.State() != Counting || r.Left() != 3 {
		t.Errorf("%v, %d left", r.State(), r.Left())
	}
	waitFor(t, "screen", func() bool { return r.Booth().Screen().State == huddle.ShareOn })
	r.Stop()
	off(t, r, "stopped before it began")
	r.o.Second = 20 * time.Millisecond
	if _, picked := r.Picked(); r.State() != Framing || !picked || r.Booth().Screen().State != huddle.ShareOff {
		t.Errorf("the countdown stopped: %v, picked %v, %v", r.State(), picked, r.Booth().Screen().State)
	}
	r.Start()
	waitFor(t, "file at the limit", func() bool { return r.State() == Filmed })
	f, _ := r.File()
	if f.Duration != 600*time.Millisecond || f.W != 640 || f.H != 400 || !f.Screen {
		t.Errorf("%v, %dx%d, screen %v", f.Duration, f.W, f.H, f.Screen)
	}
	played(t, f.Data, f.Duration, false)

	// what was being recorded is gone
	r = studio(t, VideoOptions{Mic: true})
	r.Pick(&huddle.ShareSource{ID: "window:7:0"})
	r.Start()
	waitFor(t, "recording", func() bool { return r.State() == Filming && r.Elapsed() > 300*time.Millisecond })
	r.Booth().StopScreen()
	waitFor(t, "file when its window closed", func() bool { return r.State() == Filmed })
	if f, _ := r.File(); f.Duration < 300*time.Millisecond || !f.Screen {
		t.Errorf("%v, screen %v", f.Duration, f.Screen)
	}
}

// However it is closed, nothing is left running and nothing waits.
func TestVideoClosedAnywhere(t *testing.T) {
	for name, until := range map[string]func(r *VideoRecorder){
		"at once":  func(r *VideoRecorder) {},
		"counting": func(r *VideoRecorder) { waitFor(t, "camera", r.Ready); r.Start() },
		"recording": func(r *VideoRecorder) {
			waitFor(t, "camera", r.Ready)
			r.Start()
			waitFor(t, "recording", func() bool { return r.State() == Filming })
		},
		"wrapping": func(r *VideoRecorder) {
			waitFor(t, "camera", r.Ready)
			r.Start()
			waitFor(t, "recording", func() bool { return r.State() == Filming && r.Elapsed() > 200*time.Millisecond })
			r.Stop()
		},
		"over and over": func(r *VideoRecorder) {
			for range 4 {
				waitFor(t, "camera", r.Ready)
				r.Start()
				waitFor(t, "recording", func() bool { return r.State() == Filming })
				r.Restart()
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := studio(t, VideoOptions{Camera: true, Mic: true})
			until(r)
			r.Close()
			r.Stop()
			r.Start()
			r.Restart()
			r.SetCamera(true)
			r.SetMic(true)
			if r.State() != Closed {
				t.Errorf("%v", r.State())
			}
			off(t, r, "closed")
		})
	}
}

// A file in the place of a clip: nothing is on while it is looked at, and what was on is
// on again after Start Over.
func TestVideoPut(t *testing.T) {
	r := studio(t, VideoOptions{Camera: true, Mic: true})
	waitFor(t, "camera", r.Ready)
	waitFor(t, "sound", func() bool { return r.Level() > .3 })
	if !r.Put(FileOf("a.mov", []byte("film"))) || r.State() != Filmed {
		t.Fatalf("it is %v", r.State())
	}
	off(t, r, "a file put there")
	if f, ok := r.File(); !ok || f.Name != "a.mov" {
		t.Errorf("%v %q", ok, f.Name)
	}
	if r.Put(VideoFile{}) {
		t.Error("another went over it")
	}
	r.SetCamera(true) // late
	if r.SetMic(true); func() bool { _, st := r.Mic(); return st != huddle.MicOK }() {
		t.Error("the microphone is on for a clip that is made")
	}
	off(t, r, "the camera and the microphone asked for too late")
	r.Restart()
	waitFor(t, "camera again", r.Ready)
	waitFor(t, "sound again", func() bool { return r.Level() > .3 })
	if k := kits[r]; k.cam.Load() != 1 || k.mic.Load() != 1 {
		t.Errorf("after starting over: %s", k.on())
	}
}

// A screen that can't be captured says so until it is let go of, and isn't taken for the
// failure of the next try.
func TestVideoDenied(t *testing.T) {
	r := studio(t, VideoOptions{Camera: true, Second: time.Minute}) // what fails does so before it ends
	k := kits[r]
	waitFor(t, "camera", r.Ready)
	var quit atomic.Bool
	var wg sync.WaitGroup
	for range 2 { // what comes from the camera and from the screen, much more often
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !quit.Load() {
				r.onBooth()
			}
		}()
	}
	for n := range 150 {
		k.denied.Store(true)
		r.Pick(&huddle.ShareSource{ID: "screen:1:0"})
		r.Start()
		waitFor(t, "way back", func() bool { return r.State() == Framing && r.Booth().Screen().State == huddle.ShareDenied })
		k.denied.Store(false)
		r.Start()
		if r.State() == Framing {
			t.Fatalf("try %d ended for the one before it", n)
		}
		r.Stop()
		off := func() bool { return r.State() == Framing && !r.Booth().Screen().State.Sharing() }
		waitFor(t, "end of the countdown", off)
	}
	quit.Store(true)
	wg.Wait()
	k.denied.Store(true)
	r.Start()
	waitFor(t, "way back", func() bool { return r.State() == Framing && r.Booth().Screen().State == huddle.ShareDenied })
	if r.Pick(nil); r.Booth().Screen().State != huddle.ShareOff {
		t.Errorf("let go of, it is %v", r.Booth().Screen().State)
	}
}

// deafEncoder takes no more sound.
type deafEncoder struct{ soundEncoder }

func (deafEncoder) encode([]int16, bool, func([]byte)) error { return errors.New("no more") }

// A screen that fails once the countdown is over, before its first picture, is said as one
// that failed before.
func TestVideoScreenLate(t *testing.T) {
	r := studio(t, VideoOptions{})
	k := kits[r]
	k.stuck.Store(true)
	r.Pick(&huddle.ShareSource{ID: "screen:1:0"})
	r.Start()
	waitFor(t, "recording", func() bool { return r.State() == Filming })
	k.late <- errors.New("it took too long")
	waitFor(t, "way back", func() bool { return r.State() == Framing })
	if st := r.Booth().Screen().State; st != huddle.ShareFailed {
		t.Errorf("the screen is %v", st)
	}
	off(t, r, "a screen that failed late")
}

// An encoder that stops ends the clip there; one that made nothing breaks it, and a clip
// that ended before its first picture is as if it hadn't begun.
func TestVideoStops(t *testing.T) {
	r := studio(t, VideoOptions{Camera: true, Mic: true})
	film := func() *videoTake {
		t.Helper()
		waitFor(t, "camera", r.Ready)
		r.Start()
		waitFor(t, "recording", func() bool { return r.State() == Filming })
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.take
	}
	k := film()
	waitFor(t, "pictures", func() bool { return k.begun() && r.Elapsed() > 300*time.Millisecond })
	r.fail(k, errors.New("it stopped"))
	waitFor(t, "file", func() bool { return r.State() == Filmed })
	if f, _ := r.File(); f.Duration < 300*time.Millisecond {
		t.Errorf("%v of it are left", f.Duration)
	}
	r.Restart()
	k = film() // the sound's own, which fails again as the file is made
	waitFor(t, "pictures again", func() bool { return k.begun() && r.Elapsed() > 300*time.Millisecond })
	k.mu.Lock()
	k.enc = deafEncoder{k.enc}
	k.mu.Unlock()
	waitFor(t, "file without the rest of its sound", func() bool { return r.State() == Filmed || r.State() == Broken })
	if f, ok := r.File(); !ok || f.Duration < 300*time.Millisecond {
		t.Errorf("with the sound gone it is %v, %v", r.State(), r.Err())
	}
	r.Restart()
	k = film()
	r.booth.EndRecord()
	k.mu.Lock()
	k.movie.pics = nil
	k.mu.Unlock()
	r.Stop()
	waitFor(t, "beginning", func() bool { return r.State() == Framing && r.Ready() })
	k = film()
	r.booth.EndRecord()
	k.mu.Lock()
	k.movie.pics = nil
	k.mu.Unlock()
	r.fail(k, errors.New("it stopped"))
	if r.State() != Broken {
		t.Errorf("with nothing made it is %v", r.State())
	}
	off(t, r, "broken")
}

// The sound keeps the pictures' clock, whatever the microphone does.
func TestVideoSoundInStep(t *testing.T) {
	enc, err := newSoundEncoder()
	if err != nil {
		t.Skip(err)
	}
	k := &videoTake{enc: enc}
	k.movie.sound, k.movie.hasSound = enc.kind(), true
	ten := make([]int16, Rate/100)
	at := func(ms int) { t.Helper(); _ = k.hear(ten, time.Duration(ms)*time.Millisecond) }
	for ms := 510; ms <= 1000; ms += 10 { // it took half a second to open
		at(ms)
	}
	if k.heard != Rate {
		t.Errorf("after one second it has %d samples", k.heard)
	}
	at(1030) // a hiccup isn't a gap
	if k.heard != Rate+len(ten) {
		t.Errorf("a hiccup was filled: %d", k.heard)
	}
	for range 40 { // and a burst that is ahead is left out
		at(1030)
	}
	if over := k.heard - Rate*103/100; over > Rate/10 {
		t.Errorf("it is %d samples ahead", over)
	}
	k.end()
}

// The system's AAC is the sound that went in, in its place.
func TestVideoSoundIsThere(t *testing.T) {
	tool, err := exec.LookPath("afconvert")
	if err != nil || newAAC == nil {
		t.Skip("no AAC here")
	}
	enc, err := newSoundEncoder()
	if err != nil {
		t.Fatal(err)
	}
	k := &videoTake{enc: enc}
	k.movie.sound, k.movie.hasSound, k.movie.W, k.movie.H = enc.kind(), true, 16, 16
	k.movie.picture([]byte{0, 0, 0, 1, 0x67, 66, 0, 10, 1, 0, 0, 0, 1, 0x68, 1, 2, 0, 0, 1, 0x65, 9, 9}, true, 0)
	// silence, and a click of 20 ms at half a second
	pcm := make([]int16, Rate)
	for i := range Rate / 50 {
		pcm[Rate/2+i] = int16(20000 * (1 - 2*(i/40%2)))
	}
	for at := 0; at < len(pcm); at += Rate / 100 {
		if err := k.hear(pcm[at:at+Rate/100], time.Duration(at/48+10)*time.Millisecond); err != nil {
			t.Fatal(err)
		}
	}
	f, err := k.wrap(time.Second)
	if err != nil {
		t.Fatal(err)
	}
	in, out := filepath.Join(t.TempDir(), "a.mp4"), filepath.Join(t.TempDir(), "a.wav")
	if err := os.WriteFile(in, f.Data, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(tool, "-f", "WAVE", "-d", "LEI16", in, out)
	cmd.WaitDelay = time.Second
	if said, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, said)
	}
	wav, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(wav, []byte("data"))
	wav = wav[i+8:]
	first := -1
	for s := 0; s+1 < len(wav); s += 2 {
		if v := int16(binary.LittleEndian.Uint16(wav[s:])); v > 8000 || v < -8000 {
			first = s / 2
			break
		}
	}
	if n := len(wav) / 2; n < Rate*98/100 || n > Rate*102/100 {
		t.Errorf("%d samples", n)
	}
	if off := first - Rate/2; off < -Rate/200 || off > Rate/200 {
		t.Errorf("the click is at %d, want %d", first, Rate/2)
	}
}
