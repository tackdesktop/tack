package desktop

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Foundation
#import <Foundation/Foundation.h>

static id<NSObject> clackActivity;

static void clackStayResponsive(void) {
	if (clackActivity == nil) {
		clackActivity = [[[NSProcessInfo processInfo]
			beginActivityWithOptions:NSActivityUserInitiatedAllowingIdleSystemSleep
			reason:@"Messages and reminders arrive while the window is hidden"] retain];
	}
}
*/
import "C"

// StayResponsive keeps macOS from slowing the app down (App Nap) while its
// window is hidden, when reminders and messages still have to come through.
// The computer sleeps as usual.
func StayResponsive() { C.clackStayResponsive() }
