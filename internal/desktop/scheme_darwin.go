//go:build darwin && cgo

package desktop

/*
#cgo LDFLAGS: -framework AppKit
#include <stdlib.h>
char *clackSchemeOwner(const char *url);
char *clackOwnBundle(void);
int clackSetSchemeOwner(const char *path, const char *scheme);
*/
import "C"

import (
	"fmt"
	"unsafe"
)

func schemeOwner(scheme string) string {
	u := C.CString(scheme + "://open")
	defer C.free(unsafe.Pointer(u))
	p := C.clackSchemeOwner(u)
	defer C.free(unsafe.Pointer(p))
	return C.GoString(p)
}

func ownBundle() string {
	p := C.clackOwnBundle()
	defer C.free(unsafe.Pointer(p))
	return C.GoString(p)
}

func setSchemeOwner(app, scheme string) error {
	a, s := C.CString(app), C.CString(scheme)
	defer C.free(unsafe.Pointer(a))
	defer C.free(unsafe.Pointer(s))
	if r := C.clackSetSchemeOwner(a, s); r != 0 {
		return fmt.Errorf("desktop: %s:// links stay where they are (%d)", scheme, int(r))
	}
	return nil
}
