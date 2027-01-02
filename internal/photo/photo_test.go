package photo

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// What the Mac makes of a picture in each of those formats is a JPEG of the same picture.
func TestJPEG(t *testing.T) {
	if runtime.GOOS != "darwin" {
		if _, err := JPEG(context.Background(), []byte("II*\x00 and the rest")); err == nil {
			t.Error("it was opened without a Mac")
		}
		t.Skip("only a Mac opens these")
	}
	img := image.NewRGBA(image.Rect(0, 0, 64, 40))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	for y := range 40 {
		for x := range 32 {
			img.Set(x, y, color.RGBA{G: 160, A: 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	if Foreign(b.Bytes()) {
		t.Error("a PNG opens anywhere")
	}
	dir := t.TempDir()
	from := filepath.Join(dir, "a.png")
	if err := os.WriteFile(from, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"heic", "tiff"} {
		t.Run(kind, func(t *testing.T) {
			to := filepath.Join(dir, "a."+kind)
			if out, err := exec.Command("/usr/bin/sips", "-s", "format", kind, from, "--out", to).CombinedOutput(); err != nil {
				t.Skipf("this Mac doesn't make one: %v %s", err, out)
			}
			raw, err := os.ReadFile(to)
			if err != nil {
				t.Skip(err)
			}
			if !Foreign(raw) {
				t.Fatalf("it isn't known by %q", raw[:12])
			}
			data, err := JPEG(context.Background(), raw)
			if err != nil {
				t.Fatal(err)
			}
			got, err := jpeg.Decode(bytes.NewReader(data))
			if err != nil || got.Bounds() != img.Bounds() {
				t.Fatal(err)
			}
			if r, g, _, _ := got.At(10, 20).RGBA(); g>>8 < 130 || r>>8 > 60 {
				t.Errorf("its green is %d, its red %d", g>>8, r>>8)
			}
		})
	}
	if _, err := JPEG(context.Background(), []byte("II*\x00 and nothing else")); err == nil {
		t.Error("what isn't a picture was opened")
	}
}
