package views

import "gioui.org/io/key"

// windowOpener is the App, which opens a conversation in a window of its own: WindowClick
// reports whether that is what the click being handled asks for.
type windowOpener interface {
	WindowClick() bool
	OpenInWindow(route string)
}

// withModifiers is the App's way to do something as a click with modifiers does it, nil
// where there is none.
func withModifiers(h Host) func(m key.Modifiers, f func()) {
	if c, ok := h.(interface {
		WithClickMods(m key.Modifiers, f func())
	}); ok {
		return c.WithClickMods
	}
	return nil
}
