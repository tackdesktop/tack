//go:build darwin && cgo

package huddle

/*
#cgo LDFLAGS: -framework IOKit -framework CoreFoundation
#include <CoreFoundation/CoreFoundation.h>
#include <IOKit/IOKitLib.h>

// 1 with the lid closed; 0 with it open, or without one.
static int clack_lid_closed(void) {
	io_service_t root = IOServiceGetMatchingService(0, IOServiceMatching("IOPMrootDomain"));
	if (!root) return 0;
	CFTypeRef v = IORegistryEntryCreateCFProperty(root, CFSTR("AppleClamshellState"), kCFAllocatorDefault, 0);
	IOObjectRelease(root);
	if (!v) return 0;
	int closed = CFGetTypeID(v) == CFBooleanGetTypeID() && CFBooleanGetValue((CFBooleanRef)v);
	CFRelease(v);
	return closed;
}
*/
import "C"

func init() {
	lidClosed = func() bool { return C.clack_lid_closed() != 0 }
	// a headset on the audio jack is built in too, by another name
	laptopMic = func(d AudioDevice) bool { return deviceUID(d.ID) == "BuiltInMicrophoneDevice" }
}
