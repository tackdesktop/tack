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
*/
import "C"

import "unsafe"

// New makes a device that only this process sees, and that has no sound. ok is
// false where the system makes none.
func New(uid string) (remove func(), ok bool) {
	s := C.CString(uid)
	defer C.free(unsafe.Pointer(s))
	id := C.make(s)
	return func() { C.AudioHardwareDestroyAggregateDevice(id) }, id != C.kAudioObjectUnknown
}
