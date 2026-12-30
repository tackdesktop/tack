package huddle

import (
	"sync/atomic"
	"time"
)

// A laptop with its lid closed, on a desk with a screen of its own: macOS cuts
// the built-in microphone off in hardware, yet still lists it, keeps it as the
// default and opens it. It only ever gives zeros, and the viewer talks to
// nobody. Another microphone that hears something stands in for it.

// lidClosed and laptopMic are the system's (lid_darwin.go); vars for tests.
var (
	lidClosed = func() bool { return false }
	laptopMic = func(AudioDevice) bool { return false }
	// openMicOn opens one microphone, whatever was picked (audio_malgo.go).
	openMicOn func(id string, logf func(string, ...any)) (Device, error)
)

// hearsWithin is how long a microphone has to give anything but zeros. One on
// USB starts with some.
const hearsWithin = 900 * time.Millisecond

// MicInUse is the microphone that sessions open (AudioDevice.ID): the one
// picked, or the one that stands in for it. "" is the system's default.
func MicInUse() string {
	devSel.Lock()
	defer devSel.Unlock()
	if devSel.stand != "" {
		return devSel.stand
	}
	return devSel.mic
}

// micAsleep reports whether the microphone in use is off for the lid.
func micAsleep() bool {
	if !lidClosed() {
		return false
	}
	mics, err := AudioDevices(true)
	return err == nil && laptopMic(deviceIn(mics, MicInUse()))
}

func deviceIn(mics []AudioDevice, id string) (d AudioDevice) {
	for _, m := range mics {
		if m.ID == id || id == "" && m.Default {
			return m
		}
	}
	for _, m := range mics { // it is gone: the default one opens
		if m.Default {
			return m
		}
	}
	return d
}

// standIn settles which microphone to open. asleep: the one picked is off for
// the lid, and no other hears anything.
func standIn(logf func(string, ...any)) (asleep bool) {
	devSel.Lock()
	picked, before := devSel.mic, devSel.stand
	devSel.Unlock()
	now := ""
	if lidClosed() {
		if mics, err := AudioDevices(true); err == nil && laptopMic(deviceIn(mics, picked)) {
			asleep = true
			for _, again := range []bool{true, false} { // the one from last time first
				for _, d := range mics {
					if asleep && (d.ID == before) == again && !laptopMic(d) && hears(d.ID) {
						now, asleep = d.ID, false
					}
				}
			}
			if asleep {
				logf("huddle: the lid is closed, which turns this computer's microphone off, and no other hears anything")
			} else {
				logf("huddle: the lid is closed, which turns this computer's microphone off: using another one")
			}
		}
	}
	devSel.Lock()
	if devSel.mic == picked { // else another was picked meanwhile
		devSel.stand = now
	}
	devSel.Unlock()
	return asleep
}

// hears reports whether microphone id gives anything but zeros.
func hears(id string) bool {
	if openMicOn == nil {
		return false
	}
	d, err := openMicOn(id, func(string, ...any) {})
	if err != nil {
		return false
	}
	defer d.Close()
	var told atomic.Bool
	sound := make(chan struct{})
	if d.Start(func(pcm []int16) {
		for _, v := range pcm {
			if v != 0 {
				if !told.Swap(true) {
					close(sound)
				}
				return
			}
		}
	}, nil) != nil {
		return false
	}
	select {
	case <-sound:
		return true
	case <-time.After(hearsWithin):
		return false
	}
}
