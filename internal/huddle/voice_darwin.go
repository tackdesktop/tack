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
int clack_ring_take(void *r, int16_t *pcm, int n);
int clack_ring_room(void *r, int most);
int clack_ring_dry(void *r);
void *clack_voice_open(uintptr_t h, void *ring, void *speak, const char *mic, const char *speakers, int *channels, int *step, int *err);
void clack_voice_close(void *v);
void *clack_watch_new(uintptr_t h, const char *mic, const char *speakers);
void clack_watch_free(void *w);
*/
import "C"

import (
	"encoding/hex"
	"errors"
	"fmt"
	"runtime/cgo"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

func init() { openVoiceDevice, watchAudio = openVoiceUnit, watchDevices }

// voiceUnit is macOS's own voice processing (voice_darwin.m), what FaceTime
// talks through.
type voiceUnit struct {
	moved func()
	h     cgo.Handle
	v     unsafe.Pointer
	ring  *micRing
	out   *playRing
	once  sync.Once
	told  sync.Once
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
	soundThread()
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

// playRing carries what the speakers play to the sound card's thread, a little
// ahead of it.
type playRing struct {
	p     unsafe.Pointer
	done  chan struct{}
	ahead atomic.Int64 // samples a channel
}

// How far ahead: as little as the computer lets, since all of it is delay. It
// grows each time the speakers found too little, and shrinks again slowly.
const (
	playAhead = sampleRate * 24 / 1000
	playMost  = sampleRate * 80 / 1000
	playStep  = sampleRate * 8 / 1000
	playCalm  = 30 * time.Second
)

func newPlayRing() *playRing { return &playRing{p: C.clack_ring_new(), done: make(chan struct{})} }

// run keeps the ring filled from playback, which gives stereo, until close.
func (r *playRing) run(playback func([]int16), channels int) {
	defer close(r.done)
	soundThread()
	var st, out []int16
	r.ahead.Store(playAhead)
	calm := time.Now()
	for first := true; ; first = false {
		n := int(C.clack_ring_room(r.p, C.int(int(r.ahead.Load())*channels)))
		if n < 0 {
			return
		}
		if dry := int(C.clack_ring_dry(r.p)); dry > 0 && !first { // the card starts before us
			speakersDry.Add(int64(dry))
			r.ahead.Store(min(r.ahead.Load()+playStep, playMost))
			calm = time.Now()
		} else if time.Since(calm) > playCalm {
			r.ahead.Store(max(r.ahead.Load()-playStep, playAhead))
			calm = time.Now()
		}
		frames := n / channels
		if cap(st) < frames*playChannels {
			st, out = make([]int16, frames*playChannels), make([]int16, frames)
		}
		st = st[:frames*playChannels]
		playback(st)
		pcm := st
		if channels == 1 {
			pcm = out[:frames]
			for i := range pcm {
				pcm[i] = int16((int32(st[2*i]) + int32(st[2*i+1])) / 2)
			}
		}
		C.clack_ring_write(r.p, (*C.int16_t)(unsafe.Pointer(&pcm[0])), C.int(len(pcm)))
	}
}

// take is the sound card's side, for tests.
func (r *playRing) take(pcm []int16) int {
	return int(C.clack_ring_take(r.p, (*C.int16_t)(unsafe.Pointer(&pcm[0])), C.int(len(pcm))))
}

func (r *playRing) close() {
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
	u.h = cgo.NewHandle(u)
	_, outID := SelectedAudioDevices()
	mic, out := C.CString(deviceUID(MicInUse())), C.CString(deviceUID(outID))
	defer C.free(unsafe.Pointer(mic))
	defer C.free(unsafe.Pointer(out))
	var channels, step, code C.int
	// the first callbacks come before this returns
	u.ring, u.out = newMicRing(), newPlayRing()
	if u.ring.p == nil || u.out.p == nil {
		u.h.Delete()
		u.h = 0
		return errors.New("huddle: voice processing: no memory")
	}
	go u.ring.run(capture)
	if u.v = C.clack_voice_open(C.uintptr_t(u.h), u.ring.p, u.out.p, mic, out, &channels, &step, &code); u.v == nil {
		u.ring.close()
		close(u.out.done)
		u.out.close()
		u.h.Delete()
		u.h = 0
		return fmt.Errorf("huddle: voice processing: step %d, error %d", int(step), int(code))
	}
	go u.out.run(playback, int(channels))
	return nil
}

func (u *voiceUnit) Close() {
	u.once.Do(func() {
		if u.v != nil {
			C.clack_voice_close(u.v) // no callback runs after it
			u.ring.close()
			u.out.close()
			u.h.Delete()
		}
	})
}

// watchDevices calls moved once when other devices would be opened for mic and
// speakers (AudioDevice.ID) than now: one of them is gone, or came back, or
// the system has another default.
func watchDevices(mic, speakers string, moved func()) (stop func()) {
	h := cgo.NewHandle(&voiceUnit{moved: moved})
	m, s := C.CString(deviceUID(mic)), C.CString(deviceUID(speakers))
	defer C.free(unsafe.Pointer(m))
	defer C.free(unsafe.Pointer(s))
	w := C.clack_watch_new(C.uintptr_t(h), m, s)
	return func() {
		C.clack_watch_free(w) // no callback runs after it
		h.Delete()
	}
}

// clackVoiceMoved: other devices would be opened now.
//
//export clackVoiceMoved
func clackVoiceMoved(h C.uintptr_t) {
	if u, ok := cgo.Handle(h).Value().(*voiceUnit); ok && u.moved != nil {
		u.told.Do(func() { go u.moved() })
	}
}
