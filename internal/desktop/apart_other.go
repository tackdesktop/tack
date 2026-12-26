//go:build !darwin || !cgo

package desktop

import "os/exec"

// Apart is for macOS.
func Apart(*exec.Cmd) {}

// RunApart is for macOS.
func RunApart() {}
