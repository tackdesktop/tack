package huddleui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/op"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/huddle/backdrop"
	"github.com/some-du6e/clack/internal/huddle/bgblur"
	"github.com/some-du6e/clack/internal/ui/popups"
)

// shotCamera is the camera of the huddles join makes.
var shotCamera func(func(string, ...any)) (huddle.Camera, error)

// sitter is a camera with somebody in front of it.
type sitter struct {
	id   string
	stop chan struct{}
	once sync.Once
	all  *sitters
}

type sitters struct {
	mu   sync.Mutex
	open []string
}

func (s *sitters) now() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.open, " ")
}

func (c *sitter) Pick(id string) { c.id = id }
func (c *sitter) Start(on func(*huddle.CameraFrame)) error {
	if c.id == "" {
		c.id = huddle.SelectedCamera()
	}
	c.all.mu.Lock()
	c.all.open = append(c.all.open, c.id)
	c.all.mu.Unlock()
	img, _ := bgblur.SyntheticPerson(640, 360)
	still := bgblur.FrameFromRGBA(img)
	go func() {
		for {
			select {
			case <-c.stop:
				return
			case <-time.After(40 * time.Millisecond):
				on(&huddle.CameraFrame{W: still.W, H: still.H, Y: slices.Clone(still.Y), UV: slices.Clone(still.UV), YStride: still.YStride, UVStride: still.UVStride, FullRange: still.FullRange, At: time.Now()})
			}
		}
	}()
	return nil
}

func (c *sitter) Close() {
	c.once.Do(func() {
		close(c.stop)
		c.all.mu.Lock()
		if i := slices.Index(c.all.open, c.id); i >= 0 {
			c.all.open = slices.Delete(c.all.open, i, i+1)
		}
		c.all.mu.Unlock()
	})
}

// twoCameras puts two on this computer, and says which are open.
func twoCameras(t *testing.T) *sitters {
	all := &sitters{}
	oldList, oldOk, oldCam := listCameras, cameraSupported, shotCamera
	listCameras = func() []huddle.VideoDevice {
		return []huddle.VideoDevice{{ID: "own", Name: "FaceTime HD Camera"}, {ID: "desk", Name: "Desk View Camera with a rather long name"}}
	}
	cameraSupported = func() bool { return true }
	shotCamera = func(func(string, ...any)) (huddle.Camera, error) {
		return &sitter{stop: make(chan struct{}), all: all}, nil
	}
	huddle.SelectCamera("own")
	t.Cleanup(func() {
		listCameras, cameraSupported, shotCamera = oldList, oldOk, oldCam
		huddle.SelectCamera("")
	})
	return all
}

type hand struct {
	t   *testing.T
	e   *shotEnv
	r   *input.Router
	ops op.Ops
	w   int
	h   int
}

func (h *hand) frame() {
	h.ops.Reset()
	gtx := shotCtx(&h.ops, h.w, h.h)
	gtx.Source = h.r.Source()
	h.e.w.layout(gtx)
	h.r.Frame(&h.ops)
}

func (h *hand) click(x, y int) {
	at := f32.Pt(float32(x), float32(y))
	h.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: at})
	h.frame()
	h.r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: 0, Position: at})
	h.frame()
	h.frame()
}

func (h *hand) menu(label string) {
	h.t.Helper()
	for _, it := range h.e.c.videoMenu(h.e.c.Session(), winHost{h.e.w}, image.Rect(400, 2*(h.h-50), 460, 2*(h.h-14))) {
		if it.Label == label {
			it.Do()
			h.frame()
			h.frame()
			return
		}
	}
	h.t.Fatalf("no %q in the camera's menu", label)
}

func (h *hand) top() popups.Overlay {
	h.e.w.mu.Lock()
	defer h.e.w.mu.Unlock()
	if n := len(h.e.w.overlays); n > 0 {
		return h.e.w.overlays[n-1]
	}
	return nil
}

// Video preview opens a camera for your eyes only, tries another one, and turns on
// the one you were looking at.
func TestCameraPreview(t *testing.T) {
	cams := twoCameras(t)
	e, s := windowShotEnv(t, false, 2)
	e.c.Tweak = func(o *huddle.Options) { o.OpenCamera = shotCamera }
	settle(t, e, 760, 620)
	h := &hand{t: t, e: e, r: new(input.Router), w: 760, h: 620}
	h.menu("Video preview")
	p, ok := h.top().(*cameraPreview)
	if !ok {
		t.Fatalf("on top: %T", h.top())
	}
	shown := func() bool {
		h.frame()
		_, ok, _ := p.picture(s.State())
		return ok
	}
	waitFor(t, "a picture", shown)
	if got := cams.now(); got != "own" || s.State().Camera.State != huddle.CameraOff {
		t.Errorf("open: %q, the huddle's %v", got, s.State().Camera.State)
	}
	render(t, "camera-preview", 760, 620, e.w.layout)
	got := strings.Join(hudStrings(hudSurface{w: 760, h: 620, draw: e.w.layout}), "|")
	for _, want := range []string{"Camera source", "FaceTime HD Camera", "Turn On", "Dismiss"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %s", want, got)
		}
	}
	p.at = 1 // the select's pick
	waitFor(t, "the other one", func() bool { return shown() && cams.now() == "desk" })
	if huddle.SelectedCamera() != "own" {
		t.Error("looking at a camera picked it")
	}
	h.click(p.card.Max.X-2*30, p.card.Max.Y-2*25) // Turn On
	waitFor(t, "the huddle's camera", func() bool {
		h.frame()
		return s.State().Camera.State == huddle.CameraOn && cams.now() == "desk"
	})
	if h.top() != nil || huddle.SelectedCamera() != "desk" {
		t.Errorf("after Turn On: %T, %q", h.top(), huddle.SelectedCamera())
	}

	// with yours on, the same camera isn't opened again, and Escape leaves it
	h.menu("Video preview")
	p = h.top().(*cameraPreview)
	waitFor(t, "your own picture", shown)
	if got := cams.now(); got != "desk" {
		t.Errorf("open: %q", got)
	}
	if got := strings.Join(hudStrings(hudSurface{w: 760, h: 620, draw: e.w.layout}), "|"); !strings.Contains(got, "Switch Camera") {
		t.Errorf("no Switch Camera in %s", got)
	}
	h.r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	h.frame()
	h.frame()
	if h.top() != nil || s.State().Camera.State != huddle.CameraOn {
		t.Errorf("after Escape: %T, the camera %v", h.top(), s.State().Camera.State)
	}

	// a small window: the card fits, and a press outside closes it and its camera
	h.h = 351
	h.w = 589
	s.SetCamera(false)
	h.menu("Video preview")
	p = h.top().(*cameraPreview)
	waitFor(t, "a picture in the small one", shown)
	if !p.card.In(image.Rect(0, 0, 2*589, 2*351)) {
		t.Errorf("the card is at %v", p.card)
	}
	render(t, "camera-preview-small", 589, 351, e.w.layout)
	h.click(8, 2*100)
	waitFor(t, "it closes", func() bool { h.frame(); return h.top() == nil && cams.now() == "" })

	// the window closed with it open, and then the huddle over, with no frame after: at
	// once, not when it would rest anyway
	off := func(what string) {
		t.Helper()
		for end := time.Now().Add(time.Second); cams.now() != ""; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: the camera is still on", what)
			}
		}
	}
	h.menu("Video preview")
	p = h.top().(*cameraPreview)
	waitFor(t, "a picture", shown)
	e.w.dropOverlays()
	off("the window closed")
	h.menu("Video preview")
	p = h.top().(*cameraPreview)
	waitFor(t, "a picture", shown)
	e.c.ended(nil)
	off("the huddle over")
}

type bgHost struct {
	*hcHost
	mu   sync.Mutex
	kept huddle.VideoEffect
}

func (h *bgHost) HuddleVideoEffect() huddle.VideoEffect {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.kept
}

func (h *bgHost) SetHuddleVideoEffect(e huddle.VideoEffect) {
	h.mu.Lock()
	h.kept = e
	h.mu.Unlock()
}

// Video background puts a picture behind you at once, yours too, and keeps it.
func TestPickBackground(t *testing.T) {
	twoCameras(t)
	oldStore, oldOpen, oldPick := Backgrounds, huddle.BackgroundPicture, popups.PickFiles
	Backgrounds = backdrop.Store{Dir: filepath.Join(t.TempDir(), "backgrounds")}
	huddle.BackgroundPicture = Backgrounds.Open
	t.Cleanup(func() { Backgrounds, huddle.BackgroundPicture, popups.PickFiles = oldStore, oldOpen, oldPick })
	e, s := windowShotEnv(t, false, 2)
	kept := &bgHost{hcHost: e.h}
	e.c.h = kept
	s.SetCamera(true)
	waitState(t, s, "the camera", func(st huddle.State) bool { return st.Camera.State == huddle.CameraOn })
	settle(t, e, 900, 780)
	h := &hand{t: t, e: e, r: new(input.Router), w: 900, h: 780}
	h.menu("Video background")
	m, ok := h.top().(*popups.Modal)
	if !ok {
		t.Fatalf("on top: %T", h.top())
	}
	words := func() string { return strings.Join(hudStrings(hudSurface{w: 900, h: 780, draw: e.w.layout}), "|") }
	got := words()
	for _, want := range []string{"Choose a video background", "Pick an image or upload your own", "None", "Blur", "Dusk", "Upload image", "Set Background"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %s", want, got)
		}
	}
	if s.VideoEffect() != huddle.VideoEffectNone {
		t.Errorf("before a pick: %q", s.VideoEffect())
	}
	time.Sleep(300 * time.Millisecond) // the small pictures
	h.frame()
	render(t, "background-picker", 900, 780, e.w.layout)

	// the third choice: under the camera, at the left of the first row's third column
	left := (900-520)/2 + 20
	top := 0
	for y := 2 * 420; y < 2*560 && top == 0; y += 8 {
		h.click(2*(left+2*(110)+50), y)
		if s.VideoEffect() != huddle.VideoEffectNone {
			top = y
		}
	}
	if key, _ := s.VideoEffect().Picture(); key != "DUSK" {
		t.Fatalf("the third choice put %q (at y %d)", s.VideoEffect(), top)
	}
	waitFor(t, "it kept", func() bool { return kept.HuddleVideoEffect() == s.VideoEffect() })
	waitFor(t, "the picture behind you", func() bool {
		f := s.Frame(huddle.SelfVideoKey)
		if f.Img == nil {
			return false
		}
		c := f.Img.RGBAAt(f.Img.Rect.Dx()-10, 10) // the corner: dusk's violet, not the room's beige
		return c.B > c.G+20
	})
	h.frame()
	render(t, "background-picked", 900, 780, e.w.layout)

	// yours
	blue := image.NewRGBA(image.Rect(0, 0, 320, 180))
	for i := 0; i < len(blue.Pix); i += 4 {
		copy(blue.Pix[i:], []byte{20, 60, 230, 255})
	}
	var file bytes.Buffer
	_ = png.Encode(&file, blue)
	popups.PickFiles = func(accept string, several bool) ([]core.UploadFile, error) {
		return []core.UploadFile{{Name: "wall.png", Data: file.Bytes()}}, nil
	}
	m.Press("Upload image")
	waitFor(t, "yours", func() bool { h.frame(); k, _ := s.VideoEffect().Picture(); return backdrop.IsYours(k) })
	waitFor(t, "yours behind you", func() bool {
		f := s.Frame(huddle.SelfVideoKey)
		return f.Img != nil && near(f.Img.RGBAAt(10, 10), color.RGBA{20, 60, 230, 255}, 12)
	})
	time.Sleep(200 * time.Millisecond)
	h.frame()
	if got := words(); !strings.Contains(got, "Remove image") || strings.Contains(got, "Upload image") {
		t.Errorf("with yours picked: %s", got)
	}
	render(t, "background-yours", 900, 780, e.w.layout)
	m.Press("Remove image")
	if s.VideoEffect() != huddle.VideoEffectBlur || len(Backgrounds.Yours()) != 0 { // never the room
		t.Errorf("removed: %q, %v", s.VideoEffect(), Backgrounds.Yours())
	}
	m.Press("Set Background")
	h.frame()
	h.frame()
	if h.top() != nil {
		t.Errorf("open still: %T", h.top())
	}
}

func near(a, b color.RGBA, by int) bool {
	d := func(x, y uint8) bool { return int(x)-int(y) <= by && int(y)-int(x) <= by }
	return d(a.R, b.R) && d(a.G, b.G) && d(a.B, b.B)
}
