//go:build darwin && cgo

// Package testdevice makes audio devices that come and go, for tests.
package testdevice

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework CoreAudio -framework Foundation
#include <CoreAudio/CoreAudio.h>
#include <stdlib.h>
#import <Foundation/Foundation.h>

static AudioObjectID make(const char *uid) {
	NSDictionary *d = @{@kAudioAggregateDeviceNameKey : @"Tack test", @kAudioAggregateDeviceUIDKey : @(uid), @kAudioAggregateDeviceIsPrivateKey : @1};
	AudioObjectID id = kAudioObjectUnknown;
	return AudioHardwareCreateAggregateDevice((__bridge CFDictionaryRef)d, &id) == noErr ? id : kAudioObjectUnknown;
}

static int known(const char *uid) {
	CFStringRef s = (__bridge CFStringRef)@(uid);
	AudioObjectID id = kAudioObjectUnknown;
	UInt32 size = sizeof id;
	AudioObjectPropertyAddress a = {kAudioHardwarePropertyTranslateUIDToDevice, kAudioObjectPropertyScopeGlobal, 0};
	return AudioObjectGetPropertyData(kAudioObjectSystemObject, &a, sizeof s, &s, &size, &id) == noErr && id != kAudioObjectUnknown;
}
*/
import "C"

import (
	"time"
	"unsafe"
)

// New makes a device that only this process sees, and that has no sound. ok is
// false where the system makes none. It is there on return: the system says it
// made one before others can find it.
func New(uid string) (remove func(), ok bool) {
	s := C.CString(uid)
	defer C.free(unsafe.Pointer(s))
	id := C.make(s)
	for end := time.Now().Add(5 * time.Second); id != C.kAudioObjectUnknown && C.known(s) == 0 && time.Now().Before(end); {
		time.Sleep(5 * time.Millisecond)
	}
	return func() { C.AudioHardwareDestroyAggregateDevice(id) }, id != C.kAudioObjectUnknown
}
