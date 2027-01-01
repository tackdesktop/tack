package huddle

import (
	"errors"
	"image"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/some-du6e/clack/internal/huddle/bgblur"
)

// VideoEffect is your camera's background effect: Slack's device pref
// prefs.video.effect (localStorage, not users.prefs). Preferences > Audio
// & video's "Blur your video background…" checkbox (name
// video_background_filter) toggles it between unset and "blur"; the huddle
// window's background picker also sets "bg" with an effectBgKey, one of its
// images or one of yours: here "bg:" and the key.
type VideoEffect string

const (
	VideoEffectNone VideoEffect = ""
	VideoEffectBlur VideoEffect = "blur"
)

const pictureEffect = "bg:"

// VideoEffectPicture puts the picture called key behind you.
func VideoEffectPicture(key string) VideoEffect { return pictureEffect + VideoEffect(key) }

// Picture is the key of the picture behind you, if it is one.
func (e VideoEffect) Picture() (key string, ok bool) {
	return strings.CutPrefix(string(e), pictureEffect)
}

// BackgroundPicture opens a picture by its key. The app sets it before any camera
// opens; without one, or where the picture is gone, what is behind you is blurred:
// whoever chose a picture doesn't want the room seen.
var BackgroundPicture func(key string) (image.Image, error)

var errNoPictures = errors.New("no pictures here")

// videoFX applies the effect to camera frames on the camera goroutine,
// before the self preview and the encoder (Slack's
// BackgroundWorkerVideoTransformDevice sits between the camera and both).
type videoFX struct {
	mu   sync.Mutex
	want VideoEffect

	runMu   sync.Mutex // the effect belongs to the camera goroutine
	fx      *bgblur.Effect
	shown   VideoEffect // what fx does
	from    uint64      // whose pictures its mask is of
	size    [2]int
	failed  bool
	ended   bool
	applied atomic.Int64
	took    atomic.Int64 // the last frame's processing time, ns
}

func (v *videoFX) set(e VideoEffect) {
	v.mu.Lock()
	v.want = e
	v.mu.Unlock()
}

func (v *videoFX) get() VideoEffect {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.want
}

// apply blurs what is behind the person in f, or puts a picture there. Turning it
// off frees the model, as Slack stops its worker for "none".
func (v *videoFX) apply(f *CameraFrame, logf func(string, ...any)) {
	want := v.get()
	v.runMu.Lock()
	defer v.runMu.Unlock()
	if v.ended {
		return
	}
	key, picture := want.Picture()
	if want != VideoEffectBlur && !picture {
		if v.fx != nil {
			v.fx.Close()
			v.fx = nil
		}
		return
	}
	if v.fx == nil {
		if v.failed {
			return
		}
		fx, err := bgblur.NewEffect()
		if err != nil {
			v.failed = true // Slack falls back to the plain camera too
			logf("huddle: background blur: %v", err)
			return
		}
		v.fx, v.shown = fx, VideoEffectBlur
	}
	if v.shown != want {
		var img image.Image
		if picture {
			err := errNoPictures
			if BackgroundPicture != nil {
				img, err = BackgroundPicture(key)
			}
			if err != nil {
				logf("huddle: background picture: %v", err)
				img = nil
			}
		}
		v.fx.SetPicture(img)
		v.shown = want
	}
	// another camera's mask would leave you out and show the room
	if at := [2]int{f.W, f.H}; v.from != f.from || v.size != at {
		v.fx.Reset()
		v.from, v.size = f.from, at
	}
	bf := bgblur.Frame{W: f.W, H: f.H, Y: f.Y, UV: f.UV, YStride: f.YStride, UVStride: f.UVStride, FullRange: f.FullRange, HD: f.HD, At: f.At}
	t0 := time.Now()
	v.fx.Apply(&bf)
	v.took.Store(int64(time.Since(t0)))
	v.applied.Add(1)
}

func (v *videoFX) close() { v.stop(false) }

// end is close, for good: a frame that comes late doesn't load the model again.
func (v *videoFX) end() { v.stop(true) }

func (v *videoFX) stop(ended bool) {
	v.runMu.Lock()
	defer v.runMu.Unlock()
	if v.fx != nil {
		v.fx.Close()
		v.fx = nil
	}
	v.ended = v.ended || ended
}

// SetVideoEffect changes your camera's background effect from the next
// frame, for others and in your self view.
func (s *Session) SetVideoEffect(e VideoEffect) { s.cam.fx.set(e) }

// VideoEffect is the camera's background effect.
func (s *Session) VideoEffect() VideoEffect { return s.cam.fx.get() }

// SetVideoEffect changes the preview camera's background effect.
func (p *Preview) SetVideoEffect(e VideoEffect) { p.fx.set(e) }

// VideoEffect is the preview camera's background effect.
func (p *Preview) VideoEffect() VideoEffect { return p.fx.get() }
