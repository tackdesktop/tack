package clip

import (
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

// studio is a recorder whose camera, screen and microphone are made up.
func studio(t *testing.T, o VideoOptions) *VideoRecorder {
	t.Helper()
	if !huddle.VideoClipsSupported() {
		t.Skip("nothing encodes video here")
	}
	o.Booth.Logf = t.Logf
	o.Booth.OpenCamera = func(func(string, ...any)) (huddle.Camera, error) { return huddle.NewTestCamera(320, 180, 30), nil }
	o.Booth.OpenShare = func(huddle.ShareSource, bool, func(string, ...any)) (huddle.ScreenCapture, error) {
		return huddle.NewTestScreen(640, 400, 15, false), nil
	}
	o.OpenMic = func() huddle.Device { return huddle.NewToneDevice(440) }
	if o.Second == 0 {
		o.Second = 20 * time.Millisecond
	}
	r := OpenVideo(o)
	t.Cleanup(r.Close)
	return r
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
	if r.Start(); r.State() != Counting || r.Left() != 3 {
		t.Fatalf("%v, %d left", r.State(), r.Left())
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
	if !ok || f.W != 320 || f.H != 180 || f.First == nil || !f.Screen || f.Mime != "video/mp4" || f.Duration < 1300*time.Millisecond || f.Duration > 1700*time.Millisecond {
		t.Fatalf("%v %dx%d, screen %v, %v", ok, f.W, f.H, f.Screen, f.Duration)
	}
	if r.Booth().Camera().State != huddle.CameraOff || r.Booth().Screen().State != huddle.ShareOff {
		t.Error("something is still on")
	}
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
	r.Start()
	waitFor(t, "screen", func() bool { return r.Booth().Screen().State == huddle.ShareOn })
	r.Stop()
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
		})
	}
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
