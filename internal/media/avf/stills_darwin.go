//go:build darwin && cgo

package avf

/*
#include <stdint.h>
#include <stdlib.h>
int clack_stills(const void *data, int64_t n, const char *uti, const double *at, int count, int most, int exact, void **out, int *w, int *h);
*/
import "C"

import (
	"errors"
	"image"
	"runtime"
	"time"
	"unsafe"

	"github.com/some-du6e/clack/internal/media"
)

func init() { media.Stills = stills }

func stills(data []byte, mime string, at []time.Duration, most int, exact bool) ([]*image.RGBA, error) {
	if len(data) == 0 || len(at) == 0 {
		return nil, errors.New("avf: nothing to take a picture of")
	}
	uti := C.CString(utiFor(mime, ""))
	defer C.free(unsafe.Pointer(uti))
	n := len(at)
	when := make([]C.double, n)
	for i, t := range at {
		when[i] = C.double(max(0, t).Seconds())
	}
	// what C writes pointers to is C's
	out := unsafe.Slice((*unsafe.Pointer)(C.calloc(C.size_t(n), C.size_t(unsafe.Sizeof(unsafe.Pointer(nil))))), n)
	defer C.free(unsafe.Pointer(&out[0]))
	w, h := make([]C.int, n), make([]C.int, n)
	sharp := C.int(0)
	if exact {
		sharp = 1
	}
	got := C.clack_stills(unsafe.Pointer(&data[0]), C.int64_t(len(data)), uti, &when[0], C.int(n), C.int(most), sharp, &out[0], &w[0], &h[0])
	runtime.KeepAlive(data)
	pics := make([]*image.RGBA, n)
	for i, p := range out {
		if p == nil {
			continue
		}
		img := image.NewRGBA(image.Rect(0, 0, int(w[i]), int(h[i])))
		copy(img.Pix, unsafe.Slice((*byte)(p), len(img.Pix)))
		C.free(p)
		pics[i] = img
	}
	if got == 0 {
		return nil, errors.New("avf: no picture of it")
	}
	return pics, nil
}
