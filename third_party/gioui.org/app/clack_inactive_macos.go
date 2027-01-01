// SPDX-License-Identifier: Unlicense OR MIT

//go:build darwin && !ios
// +build darwin,!ios

package app

/*
#include <AppKit/AppKit.h>

extern int gio_launchInactive;

static int appActive(void) { return [NSApp isActive] ? 1 : 0; }
*/
import "C"

// LaunchInactive is a Clack patch (CLACK_PATCHES.md §74): the app starts
// without becoming the active one, and its first window opens behind the
// active app's, as Electron's with show: false and showInactive. Call it
// before Main. It is for an app that starts again by itself; macOS only.
func LaunchInactive() { C.gio_launchInactive = 1 }

// launchedInactive: LaunchInactive was called, and nobody brought the app to
// the front since. Main thread.
func launchedInactive() bool { return C.gio_launchInactive != 0 && C.appActive() == 0 }
