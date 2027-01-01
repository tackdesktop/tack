//go:build darwin && cgo

package clip

/*
#cgo LDFLAGS: -framework AudioToolbox -framework CoreAudio
#include <stdint.h>
void *clack_aac_new(int rate, int bps, int *prime, int *status);
int clack_aac_next(void *v, const int16_t *in, int n, int end, uint8_t *out, int cap, int *left);
void clack_aac_free(void *v);
*/
import "C"

import (
	"fmt"
	"unsafe"
)

func init() { newAAC = openAAC }

// aacEncoder is macOS's own.
type aacEncoder struct {
	p    unsafe.Pointer
	lead int
	buf  []byte
}

func openAAC(bps int) (soundEncoder, error) {
	var lead, st C.int
	p := C.clack_aac_new(Rate, C.int(bps), &lead, &st)
	if p == nil {
		return nil, fmt.Errorf("AudioConverterNew: OSStatus %d", int(st))
	}
	return &aacEncoder{p: p, lead: int(lead), buf: make([]byte, 8192)}, nil
}

func (e *aacEncoder) kind() soundKind { return soundKind{aac: true, frame: 1024, lead: e.lead} }

func (e *aacEncoder) encode(pcm []int16, end bool, packet func([]byte)) error {
	for {
		var in *C.int16_t
		if len(pcm) > 0 {
			in = (*C.int16_t)(unsafe.Pointer(&pcm[0]))
		}
		last := C.int(0)
		if end {
			last = 1
		}
		var left C.int
		n := C.clack_aac_next(e.p, in, C.int(len(pcm)), last, (*C.uint8_t)(unsafe.Pointer(&e.buf[0])), C.int(len(e.buf)), &left)
		if n < 0 {
			return fmt.Errorf("aac: OSStatus %d", int(n))
		}
		pcm = pcm[len(pcm)-int(left):]
		if n == 0 {
			return nil
		}
		packet(append([]byte(nil), e.buf[:n]...))
	}
}

func (e *aacEncoder) close() {
	if e.p != nil {
		C.clack_aac_free(e.p)
		e.p = nil
	}
}
