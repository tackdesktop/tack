package huddle

import (
	"errors"
	"sync"
)

// held is a device that may be closed while it starts. What the system opens is only
// known once Start is back, and seconds may pass: a Close meanwhile would find nothing
// to close, and the camera's light, or the recording of the screen, would stay on with
// nobody left to turn it off. Whichever of the two ends last closes the device.
type held struct {
	mu         sync.Mutex
	on, closed bool
}

var errClosedEarly = errors.New("closed before it started")

func (h *held) start(start func() error, stop func()) error {
	h.mu.Lock()
	closed := h.closed
	h.mu.Unlock()
	if closed {
		return errClosedEarly
	}
	if err := start(); err != nil {
		stop() // it may have begun something
		return err
	}
	h.mu.Lock()
	closed = h.closed
	h.on = !closed
	h.mu.Unlock()
	if closed {
		stop()
		return errClosedEarly
	}
	return nil
}

func (h *held) close(stop func()) {
	h.mu.Lock()
	on := h.on
	h.on, h.closed = false, true
	h.mu.Unlock()
	if on {
		stop()
	}
}

type heldCamera struct {
	held
	cam Camera
}

func (h *heldCamera) Start(onFrame func(*CameraFrame)) error {
	return h.start(func() error { return h.cam.Start(onFrame) }, h.cam.Close)
}

func (h *heldCamera) Close() { h.close(h.cam.Close) }

// Pick is for the cameras that can be told which to be.
func (h *heldCamera) Pick(id string) {
	if c, ok := h.cam.(interface{ Pick(id string) }); ok {
		c.Pick(id)
	}
}

type heldScreen struct {
	held
	scr ScreenCapture
}

func (h *heldScreen) Start(onFrame func(*CameraFrame), onAudio func([]int16), onEnd func(error)) error {
	return h.start(func() error { return h.scr.Start(onFrame, onAudio, onEnd) }, h.scr.Close)
}

func (h *heldScreen) Close() { h.close(h.scr.Close) }
