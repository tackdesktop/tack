package huddle

import (
	"image"
	"image/color"
	"sync"
	"testing"
	"time"
)

// flatNV12 is a picture of one colour.
func flatNV12(w, h int, y, u, v byte, hd bool) *CameraFrame {
	f := &CameraFrame{}
	ensureNV12(f, w, h)
	f.HD = hd
	for i := range f.Y {
		f.Y[i] = y
	}
	for i := 0; i < len(f.UV); i += 2 {
		f.UV[i], f.UV[i+1] = u, v
	}
	return f
}

func rgbaOf(f *CameraFrame) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, f.W, f.H))
	nv12ToRGBA(img, f, 1)
	return img
}

func near(a, b color.RGBA, by int) bool {
	d := func(x, y uint8) bool { return max(int(x)-int(y), int(y)-int(x)) <= by }
	return d(a.R, b.R) && d(a.G, b.G) && d(a.B, b.B)
}

func TestBoothTogether(t *testing.T) {
	screen := flatNV12(1920, 1080, 180, 100, 150, true)
	cam := flatNV12(1280, 720, 90, 160, 90, false) // BT.601, as a small camera's
	b := &Booth{}
	copyNV12(&b.screenPic, screen)
	f := b.compose(cam, true, nil)
	if f.W != 1920 || f.H != 1080 || !f.HD {
		t.Fatalf("the picture is %dx%d, hd %v", f.W, f.H, f.HD)
	}
	got, back, you := rgbaOf(f), rgbaOf(screen), rgbaOf(cam)
	for _, c := range []struct {
		what string
		x, y int
		cam  bool
	}{
		{"the middle", 960, 540, false}, {"the camera's middle", 1792, 952, true}, {"its left edge", 1686, 952, true},
		{"its bottom edge", 1792, 1058, true}, {"its very corner", 1684, 844, false}, {"outside it", 1682, 952, false},
		{"under it", 1792, 1061, false}, {"just inside the corner", 1690, 850, true},
	} {
		want := back.RGBAAt(c.x, c.y)
		if c.cam {
			want = you.RGBAAt(0, 0)
		}
		if g := got.RGBAAt(c.x, c.y); !near(g, want, 4) {
			t.Errorf("%s (%d,%d) is %v, want %v", c.what, c.x, c.y, g, want)
		}
	}

	// alone, the camera's picture is not even copied
	if f := b.compose(cam, false, nil); f != cam {
		t.Error("the camera alone went through a copy")
	}
	full := flatNV12(640, 480, 255, 128, 128, false)
	full.FullRange = true
	if f := b.compose(full, false, nil); f.Y[0] != 235 || f.FullRange {
		t.Errorf("full levels came out as %d", f.Y[0])
	}

	// a recording that began with the camera keeps its size when a screen comes
	r := &boothRec{w: 1280, h: 720, hd: false}
	f = b.compose(nil, true, r)
	if f.W != 1280 || f.H != 720 || f.HD {
		t.Fatalf("the picture became %dx%d, hd %v", f.W, f.H, f.HD)
	}
	if g := rgbaOf(f).RGBAAt(640, 360); !near(g, back.RGBAAt(0, 0), 4) {
		t.Errorf("the screen is %v, want %v", g, back.RGBAAt(0, 0))
	}
	// and one of another shape is whole, between two black bands
	copyNV12(&b.screenPic, flatNV12(1000, 1000, 180, 128, 128, true))
	f = b.compose(nil, true, r)
	if f.Y[360*f.YStride+10] != 16 || f.Y[360*f.YStride+640] < 170 {
		t.Errorf("the bands are %d and the picture %d", f.Y[360*f.YStride+10], f.Y[360*f.YStride+640])
	}
}

// Every pixel of a scaled line is made of a whole pixel's worth.
func TestSpans(t *testing.T) {
	for _, c := range [][2]int{{720, 216}, {1138, 720}, {1822, 1152}, {1000, 1000}, {320, 1280}, {7, 3}, {3, 7}, {2, 1}, {1, 1}} {
		ss := spans(c[0], c[1])
		if len(ss) != c[1] {
			t.Fatalf("%v: %d", c, len(ss))
		}
		for i, s := range ss {
			n := 0
			for _, w := range s.w {
				n += int(w)
			}
			if n != 256 || s.at < 0 || s.at+len(s.w) > c[0] {
				t.Fatalf("%v: pixel %d is %+v", c, i, s)
			}
		}
	}
	// a ramp stays one
	src := make([]byte, 256)
	for i := range src {
		src[i] = byte(i)
	}
	dst := make([]byte, 100)
	plane(dst, 100, src, 256, 256, 1, 100, 1, 1)
	for i, v := range dst {
		want := (float64(i)+.5)*2.56 - .5
		if d := float64(v) - want; d > 1.2 || d < -1.2 {
			t.Fatalf("at %d the ramp is %d, want about %.1f", i, v, want)
		}
	}
}

type boothTake struct {
	mu    sync.Mutex
	w, h  int
	first *image.RGBA
	at    []time.Duration
	keys  []bool
	err   error
}

func (k *boothTake) recording(clock func() (time.Duration, bool)) BoothRecording {
	return BoothRecording{Clock: clock,
		Size: func(w, h int, _ bool, first *image.RGBA) {
			k.mu.Lock()
			defer k.mu.Unlock()
			k.w, k.h, k.first = w, h, first
		},
		Picture: func(au []byte, key bool, at time.Duration) {
			k.mu.Lock()
			defer k.mu.Unlock()
			k.at, k.keys = append(k.at, at), append(k.keys, key)
		},
		Failed: func(err error) {
			k.mu.Lock()
			defer k.mu.Unlock()
			k.err = err
		}}
}

func (k *boothTake) count() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return len(k.at)
}

func TestBoothRecords(t *testing.T) {
	var screens int
	o := Options{Logf: t.Logf,
		OpenCamera: func(func(string, ...any)) (Camera, error) { return NewTestCamera(320, 180, 30), nil },
		OpenShare: func(ShareSource, bool, func(string, ...any)) (ScreenCapture, error) {
			screens++
			return NewTestScreen(320, 200, 15, false), nil
		}}
	b := OpenBooth(o)
	defer b.Close()
	if b.Frame().Img != nil {
		t.Fatal("a picture with nothing on")
	}
	b.SetCamera(true)
	until(t, "a picture of the camera", func() bool { return b.Frame().Img != nil })

	var k boothTake
	var mu sync.Mutex
	began, paused := time.Now(), false
	clock := func() (time.Duration, bool) {
		mu.Lock()
		defer mu.Unlock()
		return time.Since(began), !paused
	}
	b.Record(k.recording(clock))
	until(t, "ten pictures", func() bool { return k.count() >= 10 })
	mu.Lock()
	paused = true
	mu.Unlock()
	time.Sleep(60 * time.Millisecond) // one may be on its way
	n := k.count()
	time.Sleep(200 * time.Millisecond)
	if k.count() != n {
		t.Errorf("%d pictures came while paused", k.count()-n)
	}
	mu.Lock()
	paused = false
	mu.Unlock()
	// a screen joins, the camera goes, and it goes on, the size it was
	b.SetScreen(ShareSource{ID: "screen:1:0"})
	until(t, "the screen", func() bool { return b.Screen().State == ShareOn })
	b.SetCamera(false)
	n = k.count()
	until(t, "pictures of the screen", func() bool { return k.count() >= n+5 })
	b.EndRecord()
	n = k.count()
	time.Sleep(150 * time.Millisecond)
	if k.count() != n {
		t.Error("pictures after the end")
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.err != nil || k.w != 320 || k.h != 180 || k.first == nil || !k.keys[0] {
		t.Fatalf("err %v, %dx%d, first key %v", k.err, k.w, k.h, k.keys[0])
	}
	for i := 1; i < len(k.at); i++ {
		if k.at[i]-k.at[i-1] < 20*time.Millisecond {
			t.Fatalf("pictures %d and %d are %v apart", i-1, i, k.at[i]-k.at[i-1])
		}
	}
	b.StopScreen()
	until(t, "nothing again", func() bool { return b.Frame().Img == nil })
}

func BenchmarkBoothTogether(b *testing.B) {
	k := &Booth{}
	copyNV12(&k.screenPic, flatNV12(1822, 1138, 180, 100, 150, true))
	cam := flatNV12(1280, 720, 90, 160, 90, true)
	for b.Loop() {
		k.compose(cam, true, nil)
	}
}

func BenchmarkBoothFitted(b *testing.B) {
	k := &Booth{}
	copyNV12(&k.screenPic, flatNV12(1822, 1138, 180, 100, 150, true))
	r := &boothRec{w: 1280, h: 720, hd: true}
	for b.Loop() {
		k.compose(nil, true, r)
	}
}
