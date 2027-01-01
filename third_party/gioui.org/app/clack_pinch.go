package app

import (
	"math"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
)

// pinchEvent is a trackpad's pinch at (x, y) points that made things 1+m times
// as large, as Chromium gives it to a page: the wheel with Ctrl held. Clack patch
// 71 (CLACK_PATCHES.md).
func pinchEvent(x, y float32, m float64, scale float32, t time.Duration, mods key.Modifiers) pointer.Event {
	return pointer.Event{
		Kind:      pointer.Scroll,
		Source:    pointer.Mouse,
		Pinch:     true,
		Time:      t,
		Position:  f32.Pt(x*scale, y*scale),
		Scroll:    f32.Pt(0, float32(-100*math.Log(math.Max(.1, 1+m)))*scale),
		Modifiers: mods | key.ModCtrl,
	}
}
