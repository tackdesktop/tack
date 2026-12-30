package huddle

import (
	"image"
	"testing"
	"time"

	"github.com/thesyncim/goh264"
)

// The system's conversion gives the same colours as ours, whatever the
// picture's crop and range.
func TestSystemYUV(t *testing.T) {
	if systemYUV == nil {
		t.Skip("none here")
	}
	const ys, cs, lines = 200, 104, 128
	Y, Cb, Cr := make([]byte, ys*lines), make([]byte, cs*lines/2), make([]byte, cs*lines/2)
	for y := range lines {
		for x := range ys {
			Y[y*ys+x] = byte(x*255/ys + y%3)
		}
	}
	for y := range lines / 2 {
		for x := range cs {
			Cb[y*cs+x], Cr[y*cs+x] = byte(y*255/(lines/2)), byte(255-x*255/cs)
		}
	}
	for i := range 4 {
		full, hd := i&1 != 0, i&2 != 0
		for _, c := range []struct{ w, h, x, y int }{{192, 128, 0, 0}, {160, 90, 0, 8}, {100, 64, 20, 30}} {
			a, b := image.NewRGBA(image.Rect(0, 0, c.w, c.h)), image.NewRGBA(image.Rect(0, 0, c.w, c.h))
			plainYUV(a, Y, Cb, Cr, ys, cs, c.x, c.y, full, hd)
			if !systemYUV(b, Y, Cb, Cr, ys, cs, c.x, c.y, full, hd) {
				t.Fatalf("%+v: it didn't", c)
			}
			worst := 0
			for i := range a.Pix {
				worst = max(worst, int(a.Pix[i])-int(b.Pix[i]), int(b.Pix[i])-int(a.Pix[i]))
			}
			if worst > 2 {
				t.Errorf("%+v, full %v, HD %v: off by %d", c, full, hd, worst)
			}
		}
	}
	if systemYUV(image.NewRGBA(image.Rect(0, 0, 99, 64)), Y, Cb, Cr, ys, cs, 0, 0, false, false) {
		t.Error("an odd width")
	}
}

func BenchmarkYUV(b *testing.B) {
	const w, h = 1280, 720
	Y, C, dst := make([]byte, w*h), make([]byte, w*h/4), image.NewRGBA(image.Rect(0, 0, w, h))
	for name, f := range map[string]func(){"plain": func() { plainYUV(dst, Y, C, C, w, w/2, 0, 0, false, false) }, "system": func() { yuv420ToRGBA(dst, Y, C, C, w, w/2, 0, 0, false, false) }} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				f()
			}
		})
	}
}

// What is sent says which colours it has, and is shown with those.
func TestColoursAreSaid(t *testing.T) {
	for _, hd := range []bool{false, true} {
		p := &h264Pub{what: "camera", fps: 15, bps: 500_000, minBps: 500_000}
		f := NewTestCamera(320, 240, 15).(*testCamera).render(0)
		f.HD, f.At = hd, time.Now()
		var au []byte
		p.sendTo(f, func(b []byte, _ time.Duration) error { au = append([]byte(nil), b...); return nil }, t.Logf)
		if p.enc == nil || p.enc.Name() != "VideoToolbox" {
			t.Skip("another encoder")
		}
		p.enc.Close()
		fs, err := goh264.NewDecoder().DecodeFrames(au)
		if err != nil || len(fs) != 1 {
			t.Fatal(len(fs), err)
		}
		if got := fs[0].ColorMatrix; (got == 1) != hd || got == 2 {
			t.Errorf("HD %v: it says %d", hd, got)
		}
	}
	// the one that stands in when the system's fails, also in the middle
	e, err := newPCMEncoder(64, 48)
	if err != nil {
		t.Fatal(err)
	}
	dec := goh264.NewDecoder()
	for i, hd := range []bool{false, true, false} {
		f := NewTestCamera(64, 48, 15).(*testCamera).render(i)
		f.HD = hd
		au, err := e.Encode(f, false)
		if err != nil {
			t.Fatal(err)
		}
		fs, err := dec.DecodeFrames(au)
		if err != nil || len(fs) != 1 || (fs[0].ColorMatrix == 1) != hd {
			t.Errorf("picture %d, HD %v: %d pictures, %v", i, hd, len(fs), err)
		}
	}
	// pure red, as each standard writes it
	for _, c := range []struct {
		y, cb, cr byte
		hd        bool
	}{{81, 90, 240, false}, {63, 102, 240, true}} {
		img := image.NewRGBA(image.Rect(0, 0, 2, 2))
		yuv420ToRGBA(img, []byte{c.y, c.y, c.y, c.y}, []byte{c.cb}, []byte{c.cr}, 2, 1, 0, 0, false, c.hd)
		if r, g, b := img.Pix[0], img.Pix[1], img.Pix[2]; r < 250 || g > 4 || b > 4 {
			t.Errorf("HD %v: red is %d %d %d", c.hd, r, g, b)
		}
	}
}
