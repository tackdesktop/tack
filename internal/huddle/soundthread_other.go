//go:build !darwin || !cgo

package huddle

// soundThread: only macOS has something to ask for (soundthread_darwin.go).
func soundThread() {}
