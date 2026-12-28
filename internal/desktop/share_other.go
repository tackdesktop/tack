//go:build !darwin || !cgo

package desktop

// OnShare is macOS only.
func OnShare(func(text, path string)) {}
