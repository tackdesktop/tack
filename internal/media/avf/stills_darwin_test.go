//go:build darwin && cgo

package avf

import (
	"image"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/media"
	"github.com/some-du6e/clack/internal/media/mediatest"
)

// The fixture is dark grey for a second, light grey for one, and red for the last.
func TestStills(t *testing.T) {
	for name, data := range map[string][]byte{"with sound": mediatest.GreyGreyRed, "silent": mediatest.Silent, "its index last": mediatest.MoovAtEnd} {
		at := []time.Duration{0, 500 * time.Millisecond, 1500 * time.Millisecond, 2500 * time.Millisecond, 3 * time.Second, time.Hour}
		ps, err := media.Stills(data, "video/mp4", at, 0, true)
		if err != nil || len(ps) != len(at) {
			t.Fatalf("%s: %d, %v", name, len(ps), err)
		}
		want := [][3]int{{0x40, 0x40, 0x40}, {0x40, 0x40, 0x40}, {0xc0, 0xc0, 0xc0}, {0xff, 0, 0}, {0xff, 0, 0}, {0xff, 0, 0}}
		for i, p := range ps {
			if p == nil || p.Rect.Size() != image.Pt(320, 180) {
				t.Errorf("%s at %v: %v", name, at[i], p)
				continue
			}
			c := p.RGBAAt(160, 90)
			for k, v := range []uint8{c.R, c.G, c.B} {
				if d := int(v) - want[i][k]; d < -24 || d > 24 || c.A != 0xff {
					t.Errorf("%s at %v: %v, not %v", name, at[i], c, want[i])
					break
				}
			}
		}
		if ps, err = media.Stills(data, "video/mp4", at[1:2], 80, false); err != nil || ps[0].Rect.Size() != image.Pt(80, 45) {
			t.Errorf("%s, small: %v, %v", name, ps, err)
		}
	}
	if ps, err := media.Stills([]byte("not a video at all"), "video/mp4", []time.Duration{0}, 0, true); err == nil {
		t.Errorf("of nothing: %v", ps)
	}
}
