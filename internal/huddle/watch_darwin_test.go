//go:build darwin && cgo

package huddle

import (
	"encoding/hex"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/huddle/testdevice"
)

// A picked device that goes, or comes back, has the others opened. Devices
// that have nothing to do with the huddle come and go without that.
func TestPickedDeviceGoes(t *testing.T) {
	const uid = "app.tack.test.picked"
	picked := hex.EncodeToString([]byte(uid))
	moved := make(chan string, 8)
	watch := func(what, mic, speakers string) {
		t.Cleanup(watchDevices(mic, speakers, func() { moved <- what }))
	}
	is := func(want string) {
		t.Helper()
		select {
		case got := <-moved:
			if got != want {
				t.Errorf("%q was told, not %q", got, want)
			}
		case <-time.After(5 * time.Second):
			if want != "" {
				t.Errorf("%q wasn't told", want)
			}
		}
	}
	quiet := func(when string) {
		t.Helper()
		select {
		case got := <-moved:
			t.Errorf("%s: %q was told", when, got)
		case <-time.After(700 * time.Millisecond):
		}
	}
	remove, ok := testdevice.New(uid)
	if !ok {
		t.Skip("no devices can be made here")
	}
	watch("the microphone went", picked, "")
	watch("only defaults", "", "")
	quiet("nothing happened")
	other, ok := testdevice.New("app.tack.test.other")
	if !ok {
		t.Fatal("no second device")
	}
	quiet("another device came")
	other()
	quiet("another device went")
	remove()
	is("the microphone went")
	watch("the speakers are back", "", picked)
	quiet("they aren't yet")
	remove, _ = testdevice.New(uid)
	is("the speakers are back")
	remove()
	quiet("each is told once")
}
