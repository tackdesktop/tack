package huddle

import (
	"image"
	"testing"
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
	for _, full := range []bool{false, true} {
		for _, c := range []struct{ w, h, x, y int }{{192, 128, 0, 0}, {160, 90, 0, 8}, {100, 64, 20, 30}} {
			a, b := image.NewRGBA(image.Rect(0, 0, c.w, c.h)), image.NewRGBA(image.Rect(0, 0, c.w, c.h))
			plainYUV(a, Y, Cb, Cr, ys, cs, c.x, c.y, full)
			if !systemYUV(b, Y, Cb, Cr, ys, cs, c.x, c.y, full) {
				t.Fatalf("%+v: it didn't", c)
			}
			worst := 0
			for i := range a.Pix {
				worst = max(worst, int(a.Pix[i])-int(b.Pix[i]), int(b.Pix[i])-int(a.Pix[i]))
			}
			if worst > 2 {
				t.Errorf("%+v, full %v: off by %d", c, full, worst)
			}
		}
	}
	if systemYUV(image.NewRGBA(image.Rect(0, 0, 99, 64)), Y, Cb, Cr, ys, cs, 0, 0, false) {
		t.Error("an odd width")
	}
}

func BenchmarkYUV(b *testing.B) {
	const w, h = 1280, 720
	Y, C, dst := make([]byte, w*h), make([]byte, w*h/4), image.NewRGBA(image.Rect(0, 0, w, h))
	for name, f := range map[string]func(){"plain": func() { plainYUV(dst, Y, C, C, w, w/2, 0, 0, false) }, "system": func() { yuv420ToRGBA(dst, Y, C, C, w, w/2, 0, 0, false) }} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				f()
			}
		})
	}
}
