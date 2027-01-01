package huddleui

import (
	"image"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/op"

	vclip "github.com/some-du6e/clack/internal/clip"
	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/ui/popups"
)

// studio opens a recorder in a window of w by h dp, with a made-up camera, screen and
// microphone.
func studio(t *testing.T, w, h int, o ClipOptions) (*hand, *clipWindow) {
	t.Helper()
	if !huddle.VideoClipsSupported() {
		t.Skip("nothing encodes video here")
	}
	t.Setenv("CLACK_HUDDLE_TESTSCREEN", "1")
	twoCameras(t)
	e, _ := windowShotEnv(t, false, 2)
	e.c.NoWindow = true
	e.c.Tweak = func(o *huddle.Options) {
		o.OpenCamera = shotCamera
		o.OpenShare = func(huddle.ShareSource, bool, func(string, ...any)) (huddle.ScreenCapture, error) {
			return huddle.NewTestScreen(640, 400, 15, false), nil
		}
	}
	settle(t, e, w, h)
	o.OpenMic = func() huddle.Device { return huddle.NewToneDevice(440) }
	hd := &hand{t: t, e: e, r: new(input.Router), w: w, h: h}
	e.c.RecordClip(winHost{e.w}, o)
	cw := e.c.clip.Load()
	if cw == nil {
		t.Fatal("it didn't open")
	}
	t.Cleanup(e.c.CloseClip)
	listed(t, cw)
	return hd, cw
}

// listed waits for the screens there are: later than the test, they would be the system's.
func listed(t *testing.T, w *clipWindow) {
	t.Helper()
	waitFor(t, "the screens", func() bool { w.mu.Lock(); defer w.mu.Unlock(); return len(w.sources) > 0 })
}

func (h *hand) says(what string, wants ...string) {
	h.t.Helper()
	got := strings.Join(hudStrings(hudSurface{w: h.w, h: h.h, draw: h.e.w.layout}), "|")
	for _, want := range wants {
		if !strings.Contains(got, want) {
			h.t.Errorf("%s: no %q in %s", what, want, got)
		}
	}
}

func (h *hand) never(what string, words ...string) {
	h.t.Helper()
	got := strings.Join(hudStrings(hudSurface{w: h.w, h: h.h, draw: h.e.w.layout}), "|")
	for _, w := range words {
		if strings.Contains(got, w) {
			h.t.Errorf("%s: %q in %s", what, w, got)
		}
	}
}

// right clicks the footer's last button.
func (h *hand) right(w *clipWindow) {
	r := w.m.Rect()
	h.click(r.Max.X-2*50, r.Max.Y-2*clipBar/2)
}

func TestClipWindow(t *testing.T) {
	var counts, closed atomic.Int32
	var got, saved *vclip.VideoFile
	h, w := studio(t, 900, 760, ClipOptions{
		PlayCount: func() { counts.Add(1) },
		Attach:    func(f vclip.VideoFile) { got = &f },
		Save:      func(f vclip.VideoFile) { saved = &f },
		Closed:    func() { closed.Add(1) },
	})
	h.e.c.RecordClip(winHost{h.e.w}, ClipOptions{}) // one at a time
	if h.e.c.clip.Load() != w {
		t.Fatal("a second one opened")
	}
	waitFor(t, "the picture and the screens", func() bool {
		h.frame()
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.rec.Booth().Frame().Img != nil && len(w.sources) > 0
	})
	h.says("before", "Record video clip", "Share your screen (optional)", "Upload Video", "Record")
	render(t, "clip-before", h.w, h.h, h.e.w.layout)

	// the camera's button, and back; nothing to record without it
	at := w.camAt.Add(w.m.Rect().Min)
	h.click(at.Min.X+20, at.Min.Y+20)
	if w.rec.CameraOn() {
		t.Error("the camera is still on")
	}
	render(t, "clip-no-camera", h.w, h.h, h.e.w.layout)
	h.right(w)
	if st := w.rec.State(); st != vclip.Framing {
		t.Errorf("nothing to record, and it is %v", st)
	}
	// a screen: a click picks it, another lets go of it
	tile := func() {
		r := w.m.Rect()
		h.click(r.Min.X+2*((clipWide-3*clipTileW)/2+40), r.Min.Y+2*(clipBar+clipGap+clipCamH+clipGap+8+18+50))
	}
	tile()
	if src, ok := w.rec.Picked(); !ok || src.Name != "Entire Screen" || !w.rec.Ready() {
		t.Errorf("after a click on a screen: %q, %v", src.Name, ok)
	}
	render(t, "clip-screen", h.w, h.h, h.e.w.layout)
	tile()
	if _, ok := w.rec.Picked(); ok || w.rec.Ready() {
		t.Error("a second click doesn't let go of it")
	}
	h.click(at.Min.X+20, at.Min.Y+20)
	waitFor(t, "the camera", func() bool { h.frame(); return w.rec.Ready() && w.rec.Booth().Frame().Img != nil })

	// counted down, recorded, paused with the space bar and gone on with it
	h.right(w)
	if w.rec.State() != vclip.Counting {
		t.Fatalf("after Record: %v", w.rec.State())
	}
	h.says("counting", "Recording begins in 3…", "Stop")
	h.never("counting", "Share your screen", "Upload Video", "Record video clip")
	render(t, "clip-counting", h.w, h.h, h.e.w.layout)
	waitFor(t, "the recording", func() bool { h.frame(); return w.rec.State() == vclip.Filming })
	if counts.Load() != 3 {
		t.Errorf("it sounded %d times", counts.Load())
	}
	h.says("recording", "0:00 / 5:00", "Share Screen", "Pause", "Stop")
	h.never("recording", "Start Over")
	waitFor(t, "a second", func() bool { h.frame(); return w.rec.Elapsed() > time.Second })
	render(t, "clip-recording", h.w, h.h, h.e.w.layout)
	space := func() {
		h.r.Queue(key.Event{Name: key.NameSpace, State: key.Press}, key.Event{Name: key.NameSpace, State: key.Release})
		h.frame()
		h.frame()
	}
	space()
	if w.rec.State() != vclip.Paused {
		t.Fatalf("after Space: %v", w.rec.State())
	}
	h.says("paused", "Resume", "Start Over")
	space()
	if w.rec.State() != vclip.Filming {
		t.Fatalf("after Space again: %v", w.rec.State())
	}

	// closing asks; "Keep Recording" keeps it
	h.r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	h.frame()
	h.frame()
	h.says("closing", "Delete clip?", "Keep Recording", "Delete Clip")
	ask, ok := h.top().(*popups.Modal)
	if !ok || ask == w.m {
		t.Fatalf("on top: %T", h.top())
	}
	ask.Press("Keep Recording")
	h.frame()
	if w.rec.State() != vclip.Filming || h.top() != popups.Overlay(w.m) {
		t.Fatalf("after Keep Recording: %v, %T", w.rec.State(), h.top())
	}

	h.right(w)
	waitFor(t, "the clip", func() bool { h.frame(); return w.took != nil })
	h.says("after", "Start Over", "Download", "Done")
	h.never("after", "Record video clip", "Pause")
	render(t, "clip-review", h.w, h.h, h.e.w.layout)
	if b, ok := ClipFile(w.seen); !ok || len(b) != len(w.took.Data) {
		t.Error("the player has nothing to play")
	}
	if !strings.HasPrefix(w.took.Name, "Video - ") || !strings.HasSuffix(w.took.Name, ".mp4") || strings.ContainsAny(w.took.Name, ":/") {
		t.Errorf("it is called %q", w.took.Name)
	}
	r := w.m.Rect()
	h.click(r.Max.X-2*170, r.Max.Y-2*clipBar/2)
	if saved == nil {
		t.Error("Download did nothing")
	}
	seen := w.seen
	h.right(w)
	if got == nil || got.W != 1280 && got.W != 640 || closed.Load() != 1 || h.e.c.ClipOpen() {
		t.Errorf("Done: %v, closed %d times, open %v", got != nil, closed.Load(), h.e.c.ClipOpen())
	}
	if _, ok := ClipFile(seen); ok {
		t.Error("the clip stays in memory")
	}
}

// Start Over goes back to the beginning, and Delete Clip, or the end of the session,
// leaves nothing behind.
func TestClipWindowGoes(t *testing.T) {
	attached := false
	h, w := studio(t, 900, 760, ClipOptions{Attach: func(vclip.VideoFile) { attached = true }})
	waitFor(t, "the camera", func() bool { h.frame(); return w.rec.Ready() })
	film := func() {
		t.Helper()
		w.rec.Start()
		waitFor(t, "a recording", func() bool { h.frame(); return w.rec.Elapsed() > 300*time.Millisecond })
		w.rec.Stop()
		waitFor(t, "the clip", func() bool { h.frame(); return w.took != nil })
	}
	film()
	r := w.m.Rect()
	h.click(r.Max.X-2*(20+36+8+40), r.Min.Y+2*38)
	if w.took != nil || w.rec.State() != vclip.Framing {
		t.Fatalf("after Start Over: %v, %v", w.took != nil, w.rec.State())
	}
	waitFor(t, "the camera again", func() bool { h.frame(); return w.rec.Ready() })
	h.says("again", "Record video clip")
	film()
	w.m.Dismiss()
	h.frame()
	ask, ok := h.top().(*popups.Modal)
	if !ok || ask == w.m || !ask.Press("Delete Clip") {
		t.Fatalf("on top: %T", h.top())
	}
	h.frame()
	if h.e.c.ClipOpen() || attached || w.rec.State() != vclip.Closed {
		t.Errorf("after Delete Clip: open %v, attached %v, %v", h.e.c.ClipOpen(), attached, w.rec.State())
	}
}

// openMic is a microphone that says whether it is on.
type openMic struct {
	huddle.Device
	on *atomic.Int32
}

func (m openMic) Start(in, out func([]int16)) error { m.on.Add(1); return m.Device.Start(in, out) }
func (m openMic) Close()                            { m.on.Add(-1); m.Device.Close() }

// A video from the computer is looked at with nothing on, and Start Over has on what was.
func TestClipWindowUpload(t *testing.T) {
	old := popups.PickFiles
	t.Cleanup(func() { popups.PickFiles = old })
	popups.PickFiles = func(string, bool) ([]core.UploadFile, error) {
		return []core.UploadFile{{Name: "férias.mov", Data: []byte("film")}}, nil
	}
	var on atomic.Int32
	h, w := studio(t, 900, 760, ClipOptions{})
	h.e.c.CloseClip()
	h.e.c.RecordClip(winHost{h.e.w}, ClipOptions{OpenMic: func() huddle.Device { return openMic{huddle.NewToneDevice(440), &on} }})
	w = h.e.c.clip.Load()
	listed(t, w)
	waitFor(t, "the camera and the sound", func() bool { h.frame(); return w.rec.Ready() && w.rec.Level() > .3 })
	w.upload.Click()
	waitFor(t, "the file", func() bool { h.frame(); return w.took != nil })
	waitFor(t, "quiet", func() bool { return on.Load() == 0 && w.rec.Booth().Camera().State == huddle.CameraOff })
	if w.took.Name != "férias.mov" {
		t.Errorf("it is %q", w.took.Name)
	}
	w.again.Click()
	waitFor(t, "the camera and the sound again", func() bool {
		h.frame()
		return w.took == nil && w.rec.Ready() && w.rec.Level() > .3
	})
	if on.Load() != 1 {
		t.Errorf("%d microphones are on", on.Load())
	}
	// the window goes, and with nothing recorded it takes the recorder along
	if !h.e.c.LeaveClip() || h.e.c.ClipOpen() {
		t.Error("the recorder stays behind a window that isn't there")
	}
	waitFor(t, "quiet at the end", func() bool { return on.Load() == 0 })
}

// steps is the host's window, put away and brought back.
var steps struct {
	sync.Mutex
	away bool
	n    int
}

func (h *hcHost) StepAside(string) { steps.Lock(); steps.away = true; steps.n++; steps.Unlock() }
func (h *hcHost) StepBack()        { steps.Lock(); steps.away = false; steps.n++; steps.Unlock() }

// Whatever comes together with the end of it, the panel goes and the window is back.
func TestClipWindowBack(t *testing.T) {
	old := runPanel
	t.Cleanup(func() { runPanel = old })
	runPanel = func(*miniPanel) {}
	h, w := studio(t, 900, 760, ClipOptions{})
	h.e.c.NoWindow = false
	steps.n = 0
	for n := range 60 {
		if n > 0 {
			h.e.c.RecordClip(winHost{h.e.w}, ClipOptions{OpenMic: func() huddle.Device { return huddle.NewToneDevice(440) }})
			w = h.e.c.clip.Load()
			listed(t, w)
		}
		w.rec.Pick(&huddle.ShareSource{ID: "screen:1:0", DisplayID: "1"})
		w.rec.Start()
		waitFor(t, "the window out of the way", func() bool { steps.Lock(); defer steps.Unlock(); return steps.away })
		var quit atomic.Bool
		var all sync.WaitGroup
		for range 8 {
			all.Add(1)
			go func() {
				defer all.Done()
				for !quit.Load() {
					w.changed()
				}
			}()
		}
		quit.Store(true) // the last ones come with the end, and nothing after it
		w.m.Close()
		all.Wait()
		w.mu.Lock()
		panel := w.panel
		w.mu.Unlock()
		if panel != nil || steps.away {
			t.Fatalf("closed %d times: a panel %v, the window away %v", n+1, panel != nil, steps.away)
		}
	}
	if steps.n != 120 {
		t.Errorf("it moved %d times", steps.n)
	}
}

// A change told of before the end and looked at after it opens nothing.
func TestClipWindowStale(t *testing.T) {
	var panels atomic.Int32
	old := runPanel
	t.Cleanup(func() { runPanel = old })
	runPanel = func(*miniPanel) { panels.Add(1) }
	h, w := studio(t, 900, 760, ClipOptions{})
	h.e.c.NoWindow = false
	w.rec.Pick(&huddle.ShareSource{ID: "screen:1:0", DisplayID: "1"})
	w.rec.Start()
	waitFor(t, "the panel", func() bool { return panels.Load() == 1 })
	w.mu.Lock()
	told := make(chan struct{})
	go func() { w.changed(); close(told) }()
	time.Sleep(50 * time.Millisecond) // it waits
	w.rec.Close()
	w.panel, w.hid = nil, ""
	w.mu.Unlock()
	<-told
	time.Sleep(20 * time.Millisecond)
	if n := panels.Load(); n != 1 {
		t.Errorf("%d panels were opened", n)
	}
}

// In a small window everything still can be reached.
func TestClipWindowSmall(t *testing.T) {
	h, w := studio(t, 480, 420, ClipOptions{})
	waitFor(t, "the picture", func() bool { h.frame(); return w.rec.Booth().Frame().Img != nil })
	render(t, "clip-small", h.w, h.h, h.e.w.layout)
	if r := w.m.Rect(); !r.In(image.Rect(0, 0, 2*h.w, 2*h.h)) {
		t.Errorf("the dialog is at %v", r)
	}
	h.right(w)
	if w.rec.State() != vclip.Counting {
		t.Errorf("after Record: %v", w.rec.State())
	}
}

// The panel over a screen that is being recorded: in the window's theme, with what can be
// done from there.
func TestClipPanel(t *testing.T) {
	h, w := studio(t, 900, 760, ClipOptions{})
	waitFor(t, "the picture and the screens", func() bool {
		h.frame()
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.rec.Booth().Frame().Img != nil && len(w.sources) > 0
	})
	if w.lit.Load() == w.h.Theme().Dark {
		t.Error("the panel isn't in the window's theme")
	}
	p := &miniPanel{c: h.e.c, own: w.drawPanel, wide: clipPanelW, tall: clipPanelH}
	src := w.sources[0].src
	w.rec.Pick(&src)
	r := new(input.Router)
	var ops op.Ops
	frame := func() {
		ops.Reset()
		gtx := shotCtx(&ops, clipPanelW, clipPanelH)
		gtx.Source = r.Source()
		p.layout(gtx, bareTheme(false))
		r.Frame(&ops)
	}
	says := func(what string, wants []string, never ...string) {
		t.Helper()
		got := strings.Join(hudStrings(hudSurface{w: clipPanelW, h: clipPanelH, draw: func(gtx C) { p.layout(gtx, bareTheme(false)) }}), "|")
		for _, s := range wants {
			if !strings.Contains(got, s) {
				t.Errorf("%s: no %q in %s", what, s, got)
			}
		}
		for _, s := range never {
			if strings.Contains(got, s) {
				t.Errorf("%s: %q in %s", what, s, got)
			}
		}
		for _, dark := range []bool{false, true} {
			name := "clip-panel-" + what
			if dark {
				name += "-dark"
			}
			render(t, name, clipPanelW, clipPanelH, func(gtx C) { p.layout(gtx, bareTheme(dark)) })
		}
	}
	click := func(right int) { // dp from the right edge
		at := f32.Pt(float32(shotScale*(clipPanelW-right)), float32(shotScale*clipPanelH/2))
		frame()
		r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: at})
		frame()
		r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
		frame()
		frame()
	}
	w.rec.Start()
	says("counting", []string{"Recording begins in 3…", "Stop Recording"}, "Pause")
	waitFor(t, "the recording", func() bool {
		h.frame()
		return w.rec.Elapsed() > 300*time.Millisecond && w.rec.Booth().Screen().State.Sharing()
	})
	says("recording", []string{"/ 5:00", "Recording Entire Screen", "Stop Sharing", "Pause", "Stop"}, "Resume")
	click(16 + 70 + 8 + 30)
	if st := w.rec.State(); st != vclip.Paused {
		t.Fatalf("after Pause: %v", st)
	}
	says("paused", []string{"Resume", "Stop"}, "Pause")
	click(16 + 70 + 8 + 30)
	waitFor(t, "going on", func() bool { h.frame(); return w.rec.State() == vclip.Filming })
	// without the camera there is nothing to go on with
	w.rec.SetCamera(false)
	waitFor(t, "the camera off", func() bool { h.frame(); return !w.rec.CameraOn() })
	says("screen-only", []string{"Recording Entire Screen", "Pause", "Stop"}, "Stop Sharing")
	click(16 + 30)
	waitFor(t, "the clip", func() bool { h.frame(); return w.took != nil })
	if !w.took.Screen {
		t.Error("the clip isn't a screen's")
	}
}
