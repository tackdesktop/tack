package huddle

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"math/bits"
	"math/rand/v2"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/thesyncim/goh264"
)

// recording is what each size of the test's camera looks like coded, one after
// the other: whoever sends changes it in the middle.
func recording(t testing.TB, each int, sizes ...[2]int) (aus [][]byte) {
	for k, s := range sizes {
		p := &h264Pub{what: "camera", fps: 15, bps: 1_500_000, minBps: 1_500_000, screen: true}
		c := NewTestCamera(s[0], s[1], 15).(*testCamera)
		at := time.Now()
		for n := range each {
			f := c.render(n)
			f.HD, f.At = k%2 == 0, at.Add(time.Duration(n)*time.Second/15)
			p.sendTo(f, func(b []byte, _ time.Duration) error { aus = append(aus, bytes.Clone(b)); return nil }, func(string, ...any) {})
		}
		p.closeEncoder()
	}
	return aus
}

func clip(t testing.TB) [][]byte { return sample(t, "testsrc-320x180") }

func sample(t testing.TB, name string) [][]byte {
	b, err := os.ReadFile("testdata/" + name + ".h264")
	if err != nil {
		t.Fatal(err)
	}
	return splitAU(b)
}

// drawn is what each access unit of aus looks like, nil where nothing is shown.
func drawn(t testing.TB, d decoder, aus [][]byte) (all []*image.RGBA, whole []bool) {
	for _, au := range aus {
		out, err := d.decode(au)
		if err != nil {
			t.Fatal(err)
		}
		if len(out) == 0 {
			all, whole = append(all, nil), append(whole, false)
			continue
		}
		w, h := out[0].size()
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		if !out[0].draw(img) {
			t.Fatal("not drawn")
		}
		all, whole = append(all, img), append(whole, out[0].whole())
	}
	return all, whole
}

// The system's decoder shows what ours shows, whatever the size and colours,
// also when they change in the middle.
func TestSystemDecoderShowsTheSame(t *testing.T) {
	if systemDecoder == nil {
		t.Skip("the system has none")
	}
	for name, aus := range map[string][][]byte{
		"a clip":                 clip(t),
		"sizes, one by one":      recording(t, 6, [2]int{1280, 720}, [2]int{640, 360}, [2]int{1920, 1080}, [2]int{322, 242}),
		"each picture's own set": slices.Concat(recording(t, 1, [2]int{320, 240}, [2]int{320, 240}, [2]int{320, 240})),
	} {
		sys := systemDecoder()
		a, aw := drawn(t, sys, aus)
		sys.close()
		b, bw := drawn(t, softDecoder{goh264.NewDecoder()}, aus)
		shown := 0
		for i := range a {
			if a[i] == nil || b[i] == nil || a[i].Rect != b[i].Rect || aw[i] != bw[i] {
				t.Fatalf("%s: picture %d: %v %v and %v %v", name, i, a[i] != nil, aw[i], b[i] != nil, bw[i])
			}
			shown++
			for k := range a[i].Pix {
				if d := int(a[i].Pix[k]) - int(b[i].Pix[k]); d < -2 || d > 2 {
					t.Fatalf("%s: picture %d is another at %d: %d and %d", name, i, k, a[i].Pix[k], b[i].Pix[k])
				}
			}
		}
		if shown != len(aus) || shown == 0 {
			t.Errorf("%s: %d of %d shown", name, shown, len(aus))
		}
	}
}

// Whatever else a video does is shown as ours shows it, by whichever can.
func TestAnyVideoIsShownTheSame(t *testing.T) {
	sets := recording(t, 4, [2]int{320, 240}, [2]int{640, 360})
	for name, aus := range map[string][][]byte{
		"pictures between others": slices.Concat(sample(t, "b-96x64"), sample(t, "b-96x64")),
		"whole bit by bit":        sample(t, "refresh-96x64"),
		"another size":            sets,
	} {
		d := newDecoder(t.Logf)
		a, aw := all(t, d, aus)
		d.close()
		b, bw := all(t, softDecoder{goh264.NewDecoder()}, aus)
		if n := 9; name == "pictures between others" { // ours stands in, and shows them from the next whole one on
			a, aw, b, bw = a[max(0, len(a)-n):], aw[max(0, len(aw)-n):], b[max(0, len(b)-n):], bw[max(0, len(bw)-n):]
		}
		if len(a) != len(b) || len(a) == 0 || !slices.Equal(aw, bw) {
			t.Errorf("%s: %d pictures, whole %v, and %d, %v", name, len(a), aw, len(b), bw)
			continue
		}
		for i := range a {
			if d := furthest(a[i], b[i]); d > 2 {
				t.Errorf("%s: picture %d is another, by %d", name, i, d)
			}
		}
	}
}

// Ours knows what was said of a video before it stood in.
func TestOursKnowsTheVideo(t *testing.T) {
	if systemDecoder == nil {
		t.Skip("the system has none")
	}
	aus := clip(t)
	var sets, rest []byte
	for _, n := range nals(aus[0]) {
		to := &rest
		if k := n[0] & 0x1f; k == nalSPS || k == nalPPS {
			to = &sets
		}
		*to = append(append(*to, 0, 0, 0, 1), n...)
	}
	d := newDecoder(t.Logf).(*eitherDecoder)
	defer d.close()
	_, _ = d.decode(sets)
	d.waited = mostWaited
	_, _ = d.decode(aus[1]) // no whole one yet: ours takes over
	if !d.soft {
		t.Fatal("ours doesn't stand in")
	}
	if out, err := d.decode(rest); len(out) != 1 || !out[0].whole() {
		t.Errorf("%d pictures, %v", len(out), err)
	}
}

// all is what aus look like, in the order they are shown.
func all(t testing.TB, d decoder, aus [][]byte) (pics []*image.RGBA, whole []bool) {
	for _, au := range aus {
		out, _ := d.decode(au)
		for _, p := range out {
			w, h := p.size()
			img := image.NewRGBA(image.Rect(0, 0, w, h))
			p.draw(img)
			pics, whole = append(pics, img), append(whole, p.whole())
		}
	}
	return pics, whole
}

func furthest(a, b *image.RGBA) (most int) {
	if a.Rect != b.Rect {
		return 256
	}
	for i := range a.Pix {
		most = max(most, abs(int(a.Pix[i])-int(b.Pix[i])))
	}
	return most
}

// What is missing or broken is an error or nothing, never a crash, and the next
// whole picture is shown.
func TestDecoderAfterDamage(t *testing.T) {
	aus := recording(t, 10, [2]int{320, 240})
	r := rand.New(rand.NewPCG(1, 2))
	for range 20 {
		d := newDecoder(t.Logf)
		for range 30 {
			au := bytes.Clone(aus[r.IntN(len(aus))])
			switch r.IntN(4) {
			case 0:
				au = au[:r.IntN(len(au))]
			case 1:
				for range 20 {
					au[r.IntN(len(au))] = byte(r.Uint32())
				}
			case 2:
				r.Shuffle(len(au), func(i, k int) { au[i], au[k] = au[k], au[i] })
			}
			out, _ := d.decode(au)
			for _, p := range out {
				if w, h := p.size(); w > 0 && w < 5000 && h < 5000 {
					p.draw(image.NewRGBA(image.Rect(0, 0, w, h)))
				}
			}
		}
		seen := false
		for range 3 {
			for _, au := range aus {
				out, _ := d.decode(au)
				seen = seen || len(out) > 0 && out[0].whole()
			}
		}
		if !seen {
			t.Error("nothing is shown after it")
		}
		d.close()
	}
}

// cannot is a decoder that has no use for what comes.
type cannot struct {
	err    error
	closed *bool
}

func (c cannot) decode([]byte) ([]decoded, error) { return nil, c.err }
func (c cannot) close()                           { *c.closed = true }

func TestOursStandsIn(t *testing.T) {
	old := systemDecoder
	t.Cleanup(func() { systemDecoder = old })
	aus := clip(t)
	for name, c := range map[string]struct {
		err  error
		most int // pictures until ours is there
	}{"it says so": {errNotHere, 1}, "it fails at whole ones": {errors.New("no"), len(aus)}, "it never begins": {nil, mostWaited + 1}} {
		closed := false
		systemDecoder = func() decoder { return cannot{c.err, &closed} }
		d, n := newDecoder(nil), 0
		for out := []decoded(nil); len(out) == 0 && n < 400; n++ {
			out, _ = d.decode(aus[n%len(aus)])
		}
		if n > c.most || !closed {
			t.Errorf("%s: ours is there after %d pictures, the other closed: %v", name, n, closed)
		}
		d.close()
	}
}

func TestReadingUnits(t *testing.T) {
	all := nals([]byte{0, 0, 0, 1, 0x67, 1, 2, 0, 0, 1, 0x68, 3, 0, 0, 0, 1, 0x65, 9})
	if len(all) != 3 || !bytes.Equal(all[0], []byte{0x67, 1, 2}) || !bytes.Equal(all[1], []byte{0x68, 3}) || !bytes.Equal(all[2], []byte{0x65, 9}) {
		t.Errorf("%v", all)
	}
	if len(nals(nil)) != 0 || len(nals([]byte{0, 0, 1})) != 0 || len(nals([]byte{1, 2, 3})) != 0 {
		t.Error("units where there are none")
	}
	for want, nal := range map[int][]byte{0: {0x68, 0x80}, 1: {0x68, 0b010_00000}, 2: {0x68, 0b011_00000}, 3: {0x67, 0x42, 0, 31, 0b00100_000}, 7: {0x68, 0b0001000_0}} {
		if n := setID(nal); n != want {
			t.Errorf("%v is number %d, not %d", nal, n, want)
		}
	}
	setID([]byte{0x67})
	setID([]byte{0x68, 0, 0, 0})
	for want, sei := range map[bool][]byte{true: {6, 5, 2, 0, 0, 6, 1, 0x80}, false: {6, 6, 1, 0x40}} {
		if recovers(sei) != want {
			t.Errorf("%v begins: %v", sei, !want)
		}
	}
	recovers([]byte{6})
	recovers([]byte{6, 6})
	recovers([]byte{6, 5, 0xff, 1, 6})
	if between([]byte{0x41, 0b1_00110_1_0}) || !between([]byte{0x41, 0b1_010_0000}) || !between([]byte{0x41, 0b1_00111_00}) || between([]byte{0x41, 0b1_0001000}) || between([]byte{0x41}) {
		t.Error("pictures between others are told wrongly")
	}
	p := parameters{}
	if !p.take([]byte{0x68, 0x80, 1}) || p.enough() || !p.take([]byte{0x67, 1, 2, 3, 0x80}) || !p.enough() {
		t.Error("not enough with one of each")
	}
	if whole := [][]byte{{0x67, 1, 2, 3, 0x40}, {0x68, 0x80, 1}, {0x65}}; p.from([][]byte{{0x41}}) || !p.from(whole) || p.from(whole) || len(p.all) != 2 || !p.from([][]byte{{0x67, 1, 2, 3, 0x80}}) || len(p.all) != 3 {
		t.Errorf("a whole picture with its own: %v", p.all)
	}
	p.all = [][]byte{{0x67, 1, 2, 3, 0x80}, {0x68, 0x80, 1}}
	if p.take([]byte{0x68, 0x80, 1}) || !p.take([]byte{0x68, 0x80, 2}) || len(p.all) != 2 || p.all[0][0] != 0x67 {
		t.Errorf("%v", p.all)
	}
}

// Thousands of made-up parameters in one picture are no work.
func TestMadeUpParameters(t *testing.T) {
	var units [][]byte
	for n := range 50_000 {
		v, zeros := uint32(n+1), bits.Len32(uint32(n+1))-1
		b := binary.BigEndian.AppendUint32([]byte{0x68}, v<<(31-2*zeros))
		units = append(units, append(b, 0x80))
	}
	p := parameters{}
	if p.from(units); len(p.all) > 256 {
		t.Errorf("%d are kept", len(p.all))
	}
}

func BenchmarkDecode(b *testing.B) {
	for _, s := range [][2]int{{640, 360}, {1280, 720}, {1920, 1080}} {
		aus := recording(b, 30, s)
		for name, make := range map[string]func() decoder{"system": systemDecoder, "ours": func() decoder { return softDecoder{goh264.NewDecoder()} }} {
			if make == nil {
				continue
			}
			b.Run(fmt.Sprint(name, "/", s[1]), func(b *testing.B) {
				b.ReportAllocs()
				d := make()
				defer d.close()
				img := image.NewRGBA(image.Rect(0, 0, s[0], s[1]))
				cpu := cpuTime()
				for i := range b.N {
					out, err := d.decode(aus[i%len(aus)])
					if err != nil {
						b.Fatal(err)
					}
					for _, p := range out {
						p.draw(img)
					}
				}
				b.ReportMetric(float64(cpuTime()-cpu)/1e6/float64(b.N), "cpu-ms/op")
			})
		}
	}
}
