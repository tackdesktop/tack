// Package backdrop is the pictures that may go behind you in a huddle: a few it
// draws itself, and those you add, kept in a folder on this computer.
package backdrop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"golang.org/x/image/draw"

	"github.com/some-du6e/clack/internal/exif"
	"github.com/some-du6e/clack/internal/imgcache"
)

// Made are the ones drawn here, by key, in the order they are offered.
var Made = []string{"DUSK", "SEA", "FOREST", "SAND", "NIGHT", "PAPER"}

const (
	custom = "CUSTOM_" // Slack's keys for yours
	maxW   = 1920
	maxH   = 1080
	maxIn  = 50 << 20 // of a file to read
)

// ErrNotPicture is a file that isn't a picture it can read.
var ErrNotPicture = errors.New("backdrop: not a picture")

// Store is the folder yours are kept in.
type Store struct{ Dir string }

// Yours lists them, the first added first.
func (s Store) Yours() []string {
	es, err := os.ReadDir(s.Dir)
	if err != nil {
		return nil
	}
	type one struct {
		key string
		at  time.Time
	}
	var all []one
	for _, e := range es {
		key, ok := strings.CutSuffix(e.Name(), ".jpg")
		if fi, err := e.Info(); ok && err == nil && valid(key) {
			all = append(all, one{key, fi.ModTime()})
		}
	}
	slices.SortFunc(all, func(a, b one) int {
		if c := a.at.Compare(b.at); c != 0 {
			return c
		}
		return strings.Compare(a.key, b.key)
	})
	var keys []string
	for _, o := range all {
		keys = append(keys, o.key)
	}
	return keys
}

// IsYours reports whether key is one you added.
func IsYours(key string) bool { return strings.HasPrefix(key, custom) }

func valid(key string) bool {
	id, ok := strings.CutPrefix(key, custom)
	return ok && len(id) == 16 && strings.Trim(id, "0123456789abcdef") == ""
}

// cover is the picture in raw as it is meant to be seen (a phone's are often kept lying
// down), large enough for a camera's. Opened, a photo is a hundred times its file: what
// that takes comes out of the same memory as the app's other pictures.
func cover(raw []byte) (*image.RGBA, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if apples(raw) {
		jpg, err := fromApple(ctx, raw)
		if err != nil {
			return nil, errors.Join(ErrNotPicture, err)
		}
		raw = jpg
	}
	var out *image.RGBA
	err := imgcache.WithBudget(ctx, func(b *imgcache.Budget) error {
		img, err := imgcache.DecodeBudget(raw, imgcache.MaxPixels, imgcache.MaxSide, b)
		if err != nil {
			if !errors.Is(err, imgcache.ErrTooBig) && !errors.Is(err, imgcache.ErrBusy) {
				err = errors.Join(ErrNotPicture, err)
			}
			return err
		}
		o, in := exif.Orientation(raw), img.Bounds()
		w, h := in.Dx(), in.Dy()
		lw, lh := maxW, maxH
		if exif.Swaps(o) {
			lw, lh = lh, lw
		}
		k := min(1, max(float64(lw)/float64(w), float64(lh)/float64(h))) // it covers the camera's picture
		w, h = max(1, int(float64(w)*k)), max(1, int(float64(h)*k))
		if err := imgcache.ChargeFunc(b)(3 * 4 * int64(w) * int64(h)); err != nil {
			return err
		}
		small := image.NewRGBA(image.Rect(0, 0, w, h))
		if err := imgcache.ScaleInto(small, img, in, b); err != nil {
			return err
		}
		size := image.Pt(w, h)
		if exif.Swaps(o) {
			size = image.Pt(h, w)
		}
		out = image.NewRGBA(image.Rectangle{Max: size})
		for y := range size.Y {
			for x := range size.X {
				sx, sy := exif.Source(o, w, h, x, y)
				p, q := small.Pix[small.PixOffset(sx, sy):][:4], out.Pix[out.PixOffset(x, y):][:4]
				for i := range 3 { // over white, what shows through it
					q[i] = p[i] + 255 - p[3]
				}
				q[3] = 255
			}
		}
		return nil
	})
	return out, err
}

// apples reports whether raw is what an iPhone's camera makes.
func apples(raw []byte) bool {
	return len(raw) > 12 && string(raw[4:8]) == "ftyp" && slices.Contains([]string{"heic", "heix", "heim", "heis", "mif1", "msf1", "avif"}, string(raw[8:12]))
}

// fromApple has the Mac open what nothing here can.
func fromApple(ctx context.Context, raw []byte) ([]byte, error) {
	if runtime.GOOS != "darwin" {
		return nil, errors.New("backdrop: only a Mac opens these")
	}
	dir, err := os.MkdirTemp("", "backdrop-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	from, to := filepath.Join(dir, "in.heic"), filepath.Join(dir, "out.jpg")
	if err := os.WriteFile(from, raw, 0o600); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/sips", "-s", "format", "jpeg", "-s", "formatOptions", "95", from, "--out", to)
	cmd.WaitDelay = time.Second
	if msg, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("sips: %w: %s", err, strings.TrimSpace(string(msg)))
	}
	return os.ReadFile(to)
}

// Add keeps the picture in r, no larger than a camera's, and returns its key. The
// same one twice is one.
func (s Store) Add(r io.Reader) (string, error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxIn+1))
	if err != nil {
		return "", err
	}
	if len(raw) > maxIn {
		return "", fmt.Errorf("backdrop: a file over %d MB", maxIn>>20)
	}
	out, err := cover(raw)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	key := custom + hex.EncodeToString(sum[:8])
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(s.Dir, "new-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	err = jpeg.Encode(tmp, out, &jpeg.Options{Quality: 90})
	if err = errors.Join(err, tmp.Close()); err != nil {
		return "", err
	}
	return key, os.Rename(tmp.Name(), s.path(key))
}

func (s Store) path(key string) string { return filepath.Join(s.Dir, key+".jpg") }

// Remove forgets one of yours.
func (s Store) Remove(key string) error {
	if !valid(key) {
		return ErrNotPicture
	}
	return os.Remove(s.path(key))
}

// Open is the picture called key, for a camera of 1280×720.
func (s Store) Open(key string) (image.Image, error) {
	if p, ok := made[key]; ok {
		return p.draw(1280, 720), nil
	}
	if !valid(key) {
		return nil, ErrNotPicture
	}
	f, err := os.Open(s.path(key))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return jpeg.Decode(f)
}

// Thumb is it small, w×h.
func (s Store) Thumb(key string, w, h int) (*image.RGBA, error) {
	if p, ok := made[key]; ok {
		return p.draw(w, h), nil
	}
	img, err := s.Open(key)
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	cw, ch := b.Dx(), b.Dx()*h/w
	if ch > b.Dy() {
		cw, ch = b.Dy()*w/h, b.Dy()
	}
	src := image.Rect(0, 0, max(1, cw), max(1, ch)).Add(b.Min.Add(image.Pt((b.Dx()-cw)/2, (b.Dy()-ch)/2)))
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(out, out.Bounds(), img, src, draw.Src, nil)
	return out, nil
}

type rgb [3]float64

// light is a soft patch of colour, in parts of the picture's height.
type light struct {
	x, y, r float64
	c       rgb
	by      float64
}

// scene is from one colour at the top to another at the bottom, with lights.
type scene struct {
	top, bottom rgb
	lights      []light
	horizon     float64 // where the ground begins, if it has one
	ground      rgb
}

var made = map[string]scene{
	"DUSK": {top: rgb{58, 42, 92}, bottom: rgb{238, 142, 110}, lights: []light{
		{1.25, .78, .55, rgb{255, 196, 128}, .8}, {.3, .2, .6, rgb{92, 64, 140}, .6}, {.6, .95, .5, rgb{232, 104, 112}, .5}}},
	"SEA": {top: rgb{190, 224, 236}, bottom: rgb{236, 244, 244}, horizon: .62, ground: rgb{52, 128, 150}, lights: []light{
		{.45, .3, .35, rgb{255, 255, 250}, .7}, {1.3, .9, .6, rgb{28, 92, 122}, .6}, {.5, .72, .4, rgb{120, 190, 200}, .5}}},
	"FOREST": {top: rgb{206, 222, 186}, bottom: rgb{44, 82, 58}, lights: []light{
		{.25, .5, .45, rgb{84, 128, 84}, .7}, {1.5, .55, .5, rgb{62, 104, 72}, .7}, {.85, .12, .5, rgb{248, 250, 220}, .7}, {.7, .8, .3, rgb{110, 150, 92}, .5}}},
	"SAND": {top: rgb{244, 236, 222}, bottom: rgb{214, 190, 158}, lights: []light{
		{.2, .15, .6, rgb{255, 250, 240}, .8}, {1.4, .8, .6, rgb{196, 164, 128}, .5}, {.5, 1, .5, rgb{226, 206, 176}, .6}}},
	"NIGHT": {top: rgb{14, 18, 36}, bottom: rgb{32, 40, 72}, lights: []light{
		{.25, .68, .09, rgb{255, 190, 110}, .75}, {.42, .62, .06, rgb{255, 220, 160}, .7}, {1.2, .7, .1, rgb{120, 170, 255}, .6}, {1.45, .6, .07, rgb{255, 170, 120}, .7},
		{1.62, .74, .11, rgb{255, 210, 140}, .6}, {.1, .78, .07, rgb{140, 200, 255}, .6}, {.85, .25, .8, rgb{44, 54, 104}, .6}}},
	"PAPER": {top: rgb{238, 238, 242}, bottom: rgb{222, 224, 232}, lights: []light{
		{.3, .25, .7, rgb{255, 255, 255}, .9}, {1.5, .85, .6, rgb{206, 210, 224}, .6}}},
}

func (s scene) draw(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		v := (float64(y) + .5) / float64(h)
		base := mix(s.top, s.bottom, v)
		if s.horizon > 0 {
			base = mix(mix(s.top, s.bottom, v/s.horizon), s.ground, ease((v-s.horizon+.02)/.04))
		}
		for x := range w {
			u, c := (float64(x)+.5)/float64(h), base
			for _, l := range s.lights {
				if d := math.Hypot(u-l.x, v-l.y) / l.r; d < 1 {
					c = mix(c, l.c, l.by*ease(1-d))
				}
			}
			// a dither, or the slow colours would show as bands
			n := float64((x*7919^y*104729)%64)/64 - .5
			p := img.Pix[y*img.Stride+x*4:]
			p[0], p[1], p[2], p[3] = to8(c[0]+n), to8(c[1]+n), to8(c[2]+n), 255
		}
	}
	return img
}

func mix(a, b rgb, t float64) rgb {
	t = max(0, min(t, 1))
	return rgb{a[0] + (b[0]-a[0])*t, a[1] + (b[1]-a[1])*t, a[2] + (b[2]-a[2])*t}
}

func ease(t float64) float64 {
	t = max(0, min(t, 1))
	return t * t * (3 - 2*t)
}

func to8(v float64) uint8 { return uint8(max(0, min(v+.5, 255))) }
