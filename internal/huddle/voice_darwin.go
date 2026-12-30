//go:build darwin && cgo

package huddle

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AudioToolbox -framework CoreAudio -framework Foundation
#include <stdint.h>
#include <stdlib.h>
void *clack_ring_new(void);
void clack_ring_free(void *r);
void clack_ring_write(void *r, const int16_t *pcm, int n);
int clack_ring_read(void *r, int16_t *pcm, int most);
void clack_ring_end(void *r);
void *clack_voice_open(uintptr_t h, void *ring, const char *mic, const char *speakers, int *channels, int *step, int *err);
void clack_voice_close(void *v);
*/
import "C"

import (
	"encoding/hex"
	"errors"
	"fmt"
	"runtime/cgo"
	"sync"
	"unsafe"
)

func init() { openVoiceDevice = openVoiceUnit }

// voiceUnit is macOS's own voice processing (voice_darwin.m), what FaceTime
// talks through.
type voiceUnit struct {
	moved    func()
	playback func([]int16)
	stereo   []int16 // playback's, when the unit takes one channel
	channels int
	h        cgo.Handle
	v        unsafe.Pointer
	ring     *micRing
	once     sync.Once
	told     sync.Once
}

// micRing carries what the sound card's thread heard to a goroutine
// (voice_darwin.m), so that a late goroutine is late and nothing worse.
type micRing struct {
	p    unsafe.Pointer
	done chan struct{}
}

func newMicRing() *micRing { return &micRing{p: C.clack_ring_new(), done: make(chan struct{})} }

func (r *micRing) write(pcm []int16) {
	C.clack_ring_write(r.p, (*C.int16_t)(unsafe.Pointer(&pcm[0])), C.int(len(pcm)))
}

// run gives capture all that comes until close.
func (r *micRing) run(capture func([]int16)) {
	defer close(r.done)
	buf := make([]int16, frameSamples)
	for {
		n := C.clack_ring_read(r.p, (*C.int16_t)(unsafe.Pointer(&buf[0])), C.int(len(buf)))
		if n < 0 {
			return
		}
		capture(buf[:n])
	}
}

// close ends run and waits for it. Nobody writes any more.
func (r *micRing) close() {
	C.clack_ring_end(r.p)
	<-r.done
	C.clack_ring_free(r.p)
}

func openVoiceUnit(moved func()) (Device, error) { return &voiceUnit{moved: moved}, nil }

// deviceUID is the Core Audio name in an AudioDevice.ID (miniaudio's, in
// hex); "" is the default device.
func deviceUID(id string) string {
	b, err := hex.DecodeString(id)
	if err != nil {
		return ""
	}
	return string(b)
}

func (u *voiceUnit) Start(capture, playback func([]int16)) error {
	if capture == nil || playback == nil {
		return errors.New("huddle: voice processing needs both sides")
	}
	u.playback = playback
	u.h = cgo.NewHandle(u)
	_, outID := SelectedAudioDevices()
	mic, out := C.CString(deviceUID(MicInUse())), C.CString(deviceUID(outID))
	defer C.free(unsafe.Pointer(mic))
	defer C.free(unsafe.Pointer(out))
	var channels, step, code C.int
	// the first callback may come before this returns
	u.channels = playChannels
	if u.ring = newMicRing(); u.ring.p == nil {
		u.h.Delete()
		u.h = 0
		return errors.New("huddle: voice processing: no memory")
	}
	go u.ring.run(capture)
	if u.v = C.clack_voice_open(C.uintptr_t(u.h), u.ring.p, mic, out, &channels, &step, &code); u.v == nil {
		u.ring.close()
		u.h.Delete()
		u.h = 0
		return fmt.Errorf("huddle: voice processing: step %d, error %d", int(step), int(code))
	}
	return nil
}

func (u *voiceUnit) Close() {
	u.once.Do(func() {
		if u.v != nil {
			C.clack_voice_close(u.v) // no callback runs after it
			u.ring.close()
			u.h.Delete()
		}
	})
}

//export clackVoiceOut
func clackVoiceOut(h C.uintptr_t, pcm *C.int16_t, frames, channels C.int) {
	u, ok := cgo.Handle(h).Value().(*voiceUnit)
	if !ok || frames <= 0 {
		return
	}
	out := unsafe.Slice((*int16)(unsafe.Pointer(pcm)), int(frames*channels))
	if channels == playChannels {
		u.playback(out)
		return
	}
	if need := int(frames) * playChannels; cap(u.stereo) < need {
		u.stereo = make([]int16, need)
	}
	st := u.stereo[:int(frames)*playChannels]
	u.playback(st)
	for i := range out {
		out[i] = int16((int32(st[2*i]) + int32(st[2*i+1])) / 2)
	}
}

// clackVoiceMoved: the default microphone or speakers are others now.
//
//export clackVoiceMoved
func clackVoiceMoved(h C.uintptr_t) {
	if u, ok := cgo.Handle(h).Value().(*voiceUnit); ok && u.moved != nil {
		u.told.Do(func() { go u.moved() })
	}
}
