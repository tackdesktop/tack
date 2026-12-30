//go:build darwin && cgo

package huddle

import (
	"bytes"
	"runtime"
	"testing"
	"time"

	"github.com/thesyncim/goh264"
)

// TestVTEncode: VideoToolbox encodes synthetic NV12 frames headless (no
// camera, no TCC prompt) into baseline H.264 with SPS/PPS on keyframes, a
// keyframe on request, and pictures goh264 (the receive side) decodes.
func TestVTEncode(t *testing.T) {
	const w, h = 640, 360
	enc, err := newVTEncoder(encOpts{W: w, H: h, FPS: 15, Bps: 800_000})
	if err != nil {
		t.Fatalf("VideoToolbox: %v", err)
	}
	defer enc.Close()
	cam := NewTestCamera(w, h, 15).(*testCamera)
	dec := goh264.NewDecoder()
	start := time.Now()
	var out, decoded, keys int
	var keyBytes, pBytes int
	for n := 0; n < 45; n++ {
		f := cam.render(n)
		f.At = start.Add(time.Duration(n) * time.Second / 15)
		au, err := enc.Encode(f, n == 30)
		if err != nil {
			t.Fatalf("frame %d: %v", n, err)
		}
		if au == nil {
			continue
		}
		out++
		if !bytes.HasPrefix(au, []byte{0, 0, 0, 1}) {
			t.Fatalf("frame %d: not Annex B: % x", n, au[:min(8, len(au))])
		}
		if hasIDR(au) {
			keys++
			keyBytes = len(au)
			if au[4]&0x1f != 7 {
				t.Errorf("frame %d: keyframe doesn't start with an SPS (NAL type %d)", n, au[4]&0x1f)
			} else if au[5] != 66 {
				t.Errorf("frame %d: profile_idc %d, want 66 (baseline)", n, au[5])
			}
		} else {
			pBytes = len(au)
		}
		if (n == 0 || n == 30) && !hasIDR(au) {
			t.Errorf("frame %d: no keyframe", n)
		}
		frames, err := dec.DecodeFrames(au)
		if err != nil {
			t.Fatalf("frame %d: decode: %v", n, err)
		}
		for _, p := range frames {
			decoded++
			if p.Width != w || p.Height != h {
				t.Fatalf("decoded %dx%d", p.Width, p.Height)
			}
			// the white bar on the left survives encoding
			if y := p.Y[(p.CropTop+40)*p.YStride+p.CropLeft+10]; y < 200 {
				t.Errorf("frame %d: luma %d in the white bar", n, y)
			}
		}
	}
	t.Logf("VideoToolbox: %d/45 frames out, %d decoded, %d keyframes; keyframe %d bytes, P %d bytes", out, decoded, keys, keyBytes, pBytes)
	if out < 40 || decoded < 40 {
		t.Errorf("only %d frames out, %d decoded", out, decoded)
	}
	if keys < 2 {
		t.Errorf("%d keyframes, want the first and the forced one", keys)
	}
	enc.SetBitrate(300_000)
}

// A picture is let go of once nothing is predicted from it any more: a camera
// goes on for hours, and mostly without another keyframe.
func TestDecoderLetsGo(t *testing.T) {
	const w, h = 640, 360
	enc, err := newVideoEncoder(encOpts{W: w, H: h, FPS: 15, Bps: 500_000}, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()
	dec := goh264.NewDecoder()
	live := func() float64 {
		var m runtime.MemStats
		runtime.GC()
		runtime.GC()
		runtime.ReadMemStats(&m)
		return float64(m.HeapAlloc) / (1 << 20)
	}
	f := &CameraFrame{W: w, H: h, YStride: w, UVStride: w, Y: make([]byte, w*h), UV: bytes.Repeat([]byte{128}, w*h/2), At: time.Now()}
	at50 := 0.0
	for n := range 201 { // under a keyframe's distance
		for i := range f.Y {
			f.Y[i] = byte(16 + (i+n*7)%200)
		}
		f.At = f.At.Add(time.Second / 15)
		au, err := enc.Encode(f, n == 0)
		if err != nil {
			t.Fatal(err)
		}
		if n > 0 && hasIDR(au) {
			t.Fatalf("picture %d is whole", n)
		}
		if _, err := dec.DecodeFrames(au); err != nil {
			t.Fatal(err)
		}
		if n == 50 {
			at50 = live()
		}
	}
	at200 := live()
	t.Logf("live after 50 pictures %.1f MB, after 200 %.1f MB", at50, at200)
	if at200 > at50+5 {
		t.Errorf("150 pictures more keep %.0f MB", at200-at50)
	}
	runtime.KeepAlive(dec)
}
