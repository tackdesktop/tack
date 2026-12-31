//go:build darwin && cgo

package huddle

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Accelerate -framework VideoToolbox -framework CoreMedia -framework CoreVideo -framework CoreFoundation -framework Foundation
#include <stddef.h>
#include <stdint.h>
int clack_dec_ready(void);
void *clack_dec_new(void);
void clack_dec_free(void *d);
int clack_dec_format(void *d, int n, const uint8_t *all, const size_t *sizes);
int clack_dec_decode(void *d, void *slices, size_t n, int *made);
void clack_dec_size(void *d, int *w, int *h);
int clack_dec_draw(void *d, void *dst, int stride, int w, int h);
*/
import "C"

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"slices"
	"unsafe"
)

func init() {
	if C.clack_dec_ready() != 0 {
		systemDecoder = func() decoder { return &vtDecoder{d: C.clack_dec_new()} }
	}
}

var errNotBegun = errors.New("huddle: no whole picture yet")

// vtDecoder is VideoToolbox.
type vtDecoder struct {
	d     unsafe.Pointer
	sets  parameters
	begun bool // it had a whole picture
	buf   []byte
}

func (v *vtDecoder) decode(au []byte) ([]decoded, error) {
	units, idr, whole := nals(au), false, false
	changed := v.sets.from(units)
	v.buf = v.buf[:0]
	for _, n := range units {
		switch n[0] & 0x1f {
		case nalSEI:
			whole = whole || recovers(n)
		case nalIDR, nalSlice:
			if between(n) {
				return nil, fmt.Errorf("%w (its pictures come in another order)", errNotHere)
			}
			idr = idr || n[0]&0x1f == nalIDR
			v.buf = append(binary.BigEndian.AppendUint32(v.buf, uint32(len(n))), n...)
		}
	}
	if changed && v.sets.enough() {
		all := slices.Concat(v.sets.all...)
		sizes := make([]C.size_t, len(v.sets.all))
		for i, s := range v.sets.all {
			sizes[i] = C.size_t(len(s))
		}
		if e := C.clack_dec_format(v.d, C.int(len(sizes)), (*C.uint8_t)(unsafe.Pointer(&all[0])), &sizes[0]); e != 0 {
			v.begun = false
			return nil, fmt.Errorf("%w (parameters: %d)", errNotHere, int(e))
		}
		v.begun = v.begun && !idr // with a whole one it begins anew
	}
	switch {
	case len(v.buf) == 0:
		return nil, nil
	case !v.begun && !idr || !v.sets.enough():
		return nil, errNotBegun
	}
	var made C.int
	e := C.clack_dec_decode(v.d, unsafe.Pointer(&v.buf[0]), C.size_t(len(v.buf)), &made)
	if v.begun = v.begun || made != 0; made == 0 {
		return nil, fmt.Errorf("huddle: VideoToolbox: %d", int(e))
	}
	p := vtPicture{v: v, key: idr || whole}
	var w, h C.int
	C.clack_dec_size(v.d, &w, &h)
	if p.w, p.h = int(w), int(h); (p.w|p.h)&1 != 0 || p.w == 0 {
		return nil, fmt.Errorf("%w (%dx%d)", errNotHere, p.w, p.h)
	}
	return []decoded{p}, nil
}

// known is what was said of the video, for another decoder.
func (v *vtDecoder) known() (all []byte) {
	for _, s := range v.sets.all {
		all = append(append(all, 0, 0, 0, 1), s...)
	}
	return all
}

func (v *vtDecoder) close() {
	if v.d != nil {
		C.clack_dec_free(v.d)
	}
	v.d = nil
}

type vtPicture struct {
	v    *vtDecoder
	key  bool
	w, h int
}

func (p vtPicture) whole() bool      { return p.key }
func (p vtPicture) size() (w, h int) { return p.w, p.h }

func (p vtPicture) draw(dst *image.RGBA) bool {
	if dst.Rect.Dx() != p.w || dst.Rect.Dy() != p.h {
		return false
	}
	return C.clack_dec_draw(p.v.d, unsafe.Pointer(&dst.Pix[0]), C.int(dst.Stride), C.int(p.w), C.int(p.h)) != 0
}
