package clip

import (
	"image"
	"testing"
	"time"
)

// A file that is cut, or isn't one, has no shape, and doesn't stop the reading.
func TestShape(t *testing.T) {
	for _, b := range []string{"", "abc", "\x00\x00\x00\x08moov", "\x00\x00\x00\x20moov\x00\x00\x00\x18mvhd", "\x00\x00\x00\x00moov\x00\x00\x00\x07mvhd", "\x00\x00\x00\x01moov\xff\xff\xff\xff\xff\xff\xff\xff"} {
		if d, w, h, ok := Shape([]byte(b)); ok || d != 0 || w != 0 || h != 0 {
			t.Errorf("%q: %v, %dx%d, %v", b, d, w, h, ok)
		}
	}
	if d := ticks(65_000, 1000); d != 65*time.Second {
		t.Errorf("65 s are %v", d)
	}
}

// Only the last clips' pictures are kept.
func TestPostersKept(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for i := range postersKept + 1 {
		KeepPoster([]byte{byte(i), 200}, img)
	}
	if Poster([]byte{0, 200}) != nil || Poster([]byte{postersKept, 200}) == nil {
		t.Error("the oldest is kept, or the newest isn't")
	}
}
