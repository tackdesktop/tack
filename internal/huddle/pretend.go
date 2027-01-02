package huddle

import "os"

// Pretend has this process touch no microphone, speakers, camera or screen of the
// computer: there is a tone that is heard by nobody, and pictures made up. The tests of the
// packages above this one call it before they begin. One that opens anything must not wake
// who sleeps by the computer, nor see what is on it.
func Pretend() {
	openDefaultDevice = func(func(string, ...any)) (Device, error) { return NewToneDevice(440), nil }
	openVoiceDevice, watchAudio = nil, nil
	for _, name := range []string{"CLACK_HUDDLE_TESTSCREEN", "CLACK_HUDDLE_TESTCAM"} {
		if os.Getenv(name) == "" {
			_ = os.Setenv(name, "1")
		}
	}
}
