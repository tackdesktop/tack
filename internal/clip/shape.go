package clip

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"image"
	"image/jpeg"
	"slices"
	"sync"
	"time"
)

// Shape is how long the MP4 b plays and how big its picture is: what its index says.
func Shape(b []byte) (d time.Duration, w, h int, ok bool) {
	be := binary.BigEndian
	var walk func(b []byte)
	walk = func(b []byte) {
		for len(b) >= 8 {
			n, head := uint64(be.Uint32(b)), uint64(8)
			if n == 1 && len(b) >= 16 {
				n, head = be.Uint64(b[8:]), 16
			} else if n == 0 {
				n = uint64(len(b))
			}
			if n < head || n > uint64(len(b)) {
				return
			}
			in := b[head:n]
			switch string(b[4:8]) {
			case "moov", "trak":
				walk(in)
			case "mvhd":
				switch {
				case len(in) >= 20 && in[0] == 0:
					d = ticks(uint64(be.Uint32(in[16:])), be.Uint32(in[12:]))
				case len(in) >= 32 && in[0] == 1:
					d = ticks(be.Uint64(in[24:]), be.Uint32(in[20:]))
				}
			case "tkhd": // the size is its last two fields, 16.16; sound has none
				if len(in) >= 84 {
					if x, y := int(be.Uint32(in[len(in)-8:])>>16), int(be.Uint32(in[len(in)-4:])>>16); x > 0 && y > 0 && w == 0 {
						w, h = x, y
					}
				}
			}
			b = b[n:]
		}
	}
	walk(b)
	return d, w, h, d > 0 && w > 0
}

func ticks(n uint64, scale uint32) time.Duration {
	if scale == 0 || n > 1<<40 {
		return 0
	}
	return time.Duration(float64(n) / float64(scale) * float64(time.Second))
}

// The picture of the clips made last, by what they are made of: a file has no place
// for it, and where it is sent there may be one.
var posters struct {
	sync.Mutex
	kept []poster
}

type poster struct {
	of   [sha256.Size]byte
	jpeg []byte
}

const postersKept = 8

// KeepPoster has Poster answer img for the clip data.
func KeepPoster(data []byte, img image.Image) {
	var b bytes.Buffer
	if img == nil || jpeg.Encode(&b, img, &jpeg.Options{Quality: 85}) != nil {
		return
	}
	KeepPosterJPEG(data, b.Bytes())
}

// KeepPosterJPEG is KeepPoster with the picture as Poster gives it.
func KeepPosterJPEG(data, jpeg []byte) {
	p := poster{of: sha256.Sum256(data), jpeg: jpeg}
	posters.Lock()
	defer posters.Unlock()
	posters.kept = slices.DeleteFunc(slices.Clone(posters.kept), func(o poster) bool { return o.of == p.of })
	if posters.kept = append(posters.kept, p); len(posters.kept) > postersKept {
		posters.kept = append([]poster(nil), posters.kept[1:]...)
	}
}

// Poster is the picture the clip data is shown with, a JPEG, or nil.
func Poster(data []byte) []byte {
	of := sha256.Sum256(data)
	posters.Lock()
	defer posters.Unlock()
	for _, p := range posters.kept {
		if p.of == of {
			return p.jpeg
		}
	}
	return nil
}
