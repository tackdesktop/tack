package desktop

/*
#cgo LDFLAGS: -framework CoreFoundation
#include <CoreFoundation/CoreFoundation.h>

static int tack_language(char *out, int n) {
	CFArrayRef l = CFLocaleCopyPreferredLanguages();
	if (!l) return 0;
	int ok = CFArrayGetCount(l) > 0 && CFStringGetCString((CFStringRef)CFArrayGetValueAtIndex(l, 0), out, n, kCFStringEncodingUTF8);
	CFRelease(l);
	return ok;
}
*/
import "C"

// Language is the language the person set the system to ("pt-BR"), or "".
func Language() string {
	var buf [64]C.char
	if C.tack_language(&buf[0], C.int(len(buf))) == 0 {
		return ""
	}
	return C.GoString(&buf[0])
}
