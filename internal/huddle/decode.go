package huddle

import (
	"bytes"
	"errors"
	"image"
	"slices"

	"github.com/thesyncim/goh264"
)

// decoder makes pictures of H.264. The system's own is used where there is one:
// it costs the processor next to nothing, and ours, in Go, makes several
// megabytes anew for each picture.
type decoder interface {
	// decode takes a whole access unit (Annex B). What it returns is good
	// until the next one.
	decode(au []byte) ([]decoded, error)
	close()
}

type decoded interface {
	whole() bool      // it needs no other before it
	size() (w, h int) // 0, 0: nothing that can be drawn
	draw(dst *image.RGBA) bool
}

// systemDecoder is the system's, nil where there is none.
var systemDecoder func() decoder

// errNotHere is a decoder saying that this video is not for it.
var errNotHere = errors.New("huddle: the system doesn't decode this video")

func newDecoder(logf func(string, ...any)) decoder {
	if systemDecoder == nil {
		return softDecoder{goh264.NewDecoder()}
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &eitherDecoder{decoder: systemDecoder(), logf: logf}
}

// eitherDecoder is the system's as long as it can, and then ours.
type eitherDecoder struct {
	decoder
	soft    bool
	logf    func(string, ...any)
	waited  int // access units without a whole picture to begin with
	refused int // whole pictures in a row that it couldn't decode
}

// mostWaited is how many may come before whoever sends seems to have another
// idea of a whole picture than the system: ours begins anywhere.
const mostWaited = 150

func (d *eitherDecoder) decode(au []byte) ([]decoded, error) {
	out, err := d.decoder.decode(au)
	if d.soft {
		return out, err
	}
	switch {
	case len(out) > 0:
		d.waited, d.refused = 0, 0
		return out, err
	case err != nil && hasIDR(au):
		d.refused++
	default:
		d.waited++
	}
	if !errors.Is(err, errNotHere) && d.refused < 2 && d.waited < mostWaited {
		return out, err
	}
	d.logf("huddle: decoding this video here: %v", err)
	d.decoder.close()
	d.decoder, d.soft = softDecoder{goh264.NewDecoder()}, true
	return d.decoder.decode(au)
}

// ---- in Go ----

type softDecoder struct{ d *goh264.Decoder }

func (s softDecoder) decode(au []byte) (out []decoded, err error) {
	frames, err := s.d.DecodeFrames(au)
	for _, f := range frames {
		out = append(out, softPicture{f})
	}
	return out, err
}

func (softDecoder) close() {}

type softPicture struct{ *goh264.Frame }

func (p softPicture) whole() bool { return p.KeyFrame }

func (p softPicture) size() (w, h int) {
	f := p.Frame
	w, h = f.Width, f.Height
	if f.BitDepthLuma > 8 || len(f.Y) == 0 || f.ChromaFormatIDC != 1 || w <= 0 || h <= 0 || f.YStride <= 0 || f.CStride <= 0 ||
		(f.CropTop+h-1)*f.YStride+f.CropLeft+w > len(f.Y) ||
		((f.CropTop+h-1)/2)*f.CStride+(f.CropLeft+w-1)/2 >= min(len(f.Cb), len(f.Cr)) {
		return 0, 0
	}
	return w, h
}

func (p softPicture) draw(dst *image.RGBA) bool {
	f := p.Frame
	yuv420ToRGBA(dst, f.Y, f.Cb, f.Cr, f.YStride, f.CStride, f.CropLeft, f.CropTop, f.VideoFullRangeFlag == 1, f.ColorMatrix == 1) // -1: it says nothing, which is video range
	return true
}

// ---- reading H.264 ----

const (
	nalSlice, nalIDR, nalSEI, nalSPS, nalPPS = 1, 5, 6, 7, 8
)

// nals are the units of an access unit, without their start codes.
func nals(au []byte) (all [][]byte) {
	start := []byte{0, 0, 1}
	i := bytes.Index(au, start)
	for i >= 0 {
		au = au[i+3:]
		one := au
		if i = bytes.Index(au, start); i >= 0 {
			one = au[:i]
		}
		if one = bytes.TrimRight(one, "\x00"); len(one) > 0 {
			all = append(all, one)
		}
	}
	return all
}

// recovers reports that a SEI unit marks a picture that can be begun with.
func recovers(sei []byte) bool {
	number := func(b []byte) (n int, rest []byte) {
		for len(b) > 0 {
			c := b[0]
			n, b = n+int(c), b[1:]
			if c != 255 {
				break
			}
		}
		return n, b
	}
	for b := sei[1:]; len(b) > 1; {
		var kind, size int
		kind, b = number(b)
		size, b = number(b)
		if kind == 6 {
			return true
		}
		b = b[min(size, len(b)):]
	}
	return false
}

// setID is the number of a sequence's or a picture's parameters: the first
// Exp-Golomb code in it.
func setID(nal []byte) int {
	b := nal[1:]
	if nal[0]&0x1f == nalSPS {
		b = b[min(3, len(b)):]
	}
	bit := func(i int) int {
		if i/8 >= len(b) {
			return 1
		}
		return int(b[i/8]>>(7-i%8)) & 1
	}
	zeros := 0
	for zeros < 9 && bit(zeros) == 0 {
		zeros++
	}
	n := 0
	for i := range zeros + 1 {
		n = n<<1 | bit(zeros+i)
	}
	return n - 1
}

// parameters are the sets a video needs to be read, the newest of each number.
type parameters struct {
	all [][]byte
}

// take keeps a set, and reports whether it is another than before.
func (p *parameters) take(nal []byte) bool {
	same := func(o []byte) bool { return o[0]&0x1f == nal[0]&0x1f && setID(o) == setID(nal) }
	if i := slices.IndexFunc(p.all, same); i >= 0 {
		if bytes.Equal(p.all[i], nal) {
			return false
		}
		p.all[i] = bytes.Clone(nal)
		return true
	}
	p.all = append(p.all, bytes.Clone(nal))
	slices.SortStableFunc(p.all, func(a, b []byte) int { return int(a[0]&0x1f) - int(b[0]&0x1f) }) // the sequence's first
	return true
}

func (p *parameters) enough() bool {
	return len(p.all) > 1 && p.all[0][0]&0x1f == nalSPS && p.all[len(p.all)-1][0]&0x1f == nalPPS
}
