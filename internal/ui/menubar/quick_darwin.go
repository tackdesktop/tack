//go:build darwin && cgo

package menubar

/*
#include <stdlib.h>
#include "quick_darwin.h"
*/
import "C"

import "unsafe"

func setStatus(label, tip, spec string) {
	l, t, s := C.CString(label), C.CString(tip), C.CString(spec)
	defer C.free(unsafe.Pointer(l))
	defer C.free(unsafe.Pointer(t))
	defer C.free(unsafe.Pointer(s))
	C.clack_quick_status(l, t, s)
}

func hideStatus() { C.clack_quick_hide() }

func setDock(spec string) {
	s := C.CString(spec)
	defer C.free(unsafe.Pointer(s))
	C.clack_quick_dock(s)
}

// quickDump describes a menu made from spec, for tests: one line per item,
// tabs for depth. Main thread.
func quickDump(spec string) string {
	s := C.CString(spec)
	defer C.free(unsafe.Pointer(s))
	d := C.clack_quick_dump(s)
	defer C.free(unsafe.Pointer(d))
	return C.GoString(d)
}

//export clackQuickChoose
func clackQuickChoose(id C.int) { chooseQuick(int(id)) }
