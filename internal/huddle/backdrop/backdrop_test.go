package backdrop

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestYours(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "backgrounds")}
	if got := s.Yours(); got != nil {
		t.Fatalf("before any: %v", got)
	}
	pic := func(w, h int, c color.Color) []byte {
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		for i := 0; i < len(img.Pix); i += 4 {
			r, g, b, a := c.RGBA()
			copy(img.Pix[i:], []byte{byte(r >> 8), byte(g >> 8), byte(b >> 8), byte(a >> 8)})
		}
		var b bytes.Buffer
		_ = png.Encode(&b, img)
		return b.Bytes()
	}
	wide, err := s.Add(bytes.NewReader(pic(4000, 1000, color.RGBA{200, 0, 0, 255})))
	if err != nil || !IsYours(wide) {
		t.Fatal(wide, err)
	}
	img, err := s.Open(wide)
	if err != nil || img.Bounds().Dx() != 4000 || img.Bounds().Dy() != 1000 { // it covers no more than it has
		t.Errorf("%v %v", img.Bounds(), err)
	}
	big, err := s.Add(bytes.NewReader(pic(3840, 2160, color.RGBA{0, 0, 200, 255})))
	if err != nil {
		t.Fatal(err)
	}
	if img, err = s.Open(big); err != nil || img.Bounds().Dx() != 1920 {
		t.Errorf("%v %v", img.Bounds(), err)
	}
	if again, err := s.Add(bytes.NewReader(pic(3840, 2160, color.RGBA{0, 0, 200, 255}))); err != nil || again != big {
		t.Errorf("the same one again: %q, %v", again, err)
	}
	if got := s.Yours(); len(got) != 2 || !slices.Contains(got, wide) {
		t.Errorf("yours %v", got)
	}
	th, err := s.Thumb(big, 92, 52)
	if err != nil || th.Bounds().Dx() != 92 || th.RGBAAt(40, 20).B < 190 {
		t.Errorf("small: %v %v", th.RGBAAt(40, 20), err)
	}
	if err := s.Remove(big); err != nil || len(s.Yours()) != 1 {
		t.Errorf("removed: %v, %v", s.Yours(), err)
	}
	if _, err := s.Open(big); err == nil {
		t.Error("it is there still")
	}
	if _, err := s.Add(strings.NewReader("<svg/>")); !errors.Is(err, ErrNotPicture) {
		t.Errorf("not a picture: %v", err)
	}
	for _, key := range []string{"CUSTOM_../../x", "CUSTOM_", "", "LIVING_ROOM", "CUSTOM_0123456789abcdeg"} {
		if _, err := s.Open(key); err == nil || s.Remove(key) == nil {
			t.Errorf("%q opens", key)
		}
	}
	if es, _ := os.ReadDir(s.Dir); len(es) != 1 {
		t.Errorf("left behind: %v", es)
	}
}

func TestMade(t *testing.T) {
	s := Store{}
	if len(Made) != len(made) {
		t.Fatalf("%d offered, %d drawn", len(Made), len(made))
	}
	for _, key := range Made {
		img, err := s.Open(key)
		if err != nil || img.Bounds() != image.Rect(0, 0, 1280, 720) {
			t.Fatalf("%s: %v", key, err)
		}
		if dir := os.Getenv("CLACK_SHOTS"); dir != "" {
			f, err := os.Create(filepath.Join(dir, "backdrop-"+strings.ToLower(key)+".png"))
			if err != nil {
				t.Fatal(err)
			}
			_ = png.Encode(f, img)
			f.Close()
		}
	}
}
