//go:build darwin && cgo

package desktop

// #cgo LDFLAGS: -framework AppKit
// void tack_share_on(void);
import "C"

import "sync/atomic"

var onShare atomic.Pointer[func(text, path string)]

// OnShare calls f with what other apps hand over from their Services menu:
// a text, or one file at a time. f runs on a goroutine of its own.
func OnShare(f func(text, path string)) {
	onShare.Store(&f)
	C.tack_share_on()
}

//export goTackShare
func goTackShare(text, path *C.char) {
	f := onShare.Load()
	if f == nil {
		return
	}
	var t, p string
	if text != nil {
		t = C.GoString(text)
	}
	if path != nil {
		p = C.GoString(path)
	}
	go (*f)(t, p)
}
