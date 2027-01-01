// SPDX-License-Identifier: Unlicense OR MIT

//go:build !darwin || ios
// +build !darwin ios

package app

// LaunchInactive is a Clack patch (CLACK_PATCHES.md §74), for macOS; elsewhere
// it does nothing.
func LaunchInactive() {}
