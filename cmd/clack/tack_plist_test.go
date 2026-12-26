package main

import (
	"os"
	"strings"
	"testing"
)

// macOS ends an app that asks for the microphone or the camera without
// saying what for.
func TestTackSaysWhatItUses(t *testing.T) {
	raw, err := os.ReadFile("../../packaging/macos/Info-Tack.plist")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"NSMicrophoneUsageDescription", "NSCameraUsageDescription"} {
		if !strings.Contains(string(raw), "<key>"+k+"</key>\n\t<string>O Tack usa") {
			t.Errorf("no %s", k)
		}
	}
}
