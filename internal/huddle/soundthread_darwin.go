//go:build darwin && cgo

package huddle

// #include <pthread.h>
// #include <pthread/qos.h>
// static void clack_sound_thread(void) { pthread_set_qos_class_self_np(QOS_CLASS_USER_INTERACTIVE, 0); }
import "C"

import "runtime"

// soundThread gives the calling goroutine a thread of its own that the system
// lets run before others: on a busy computer an ordinary one waits its turn
// for longer than a word lasts. It is for good; the thread ends with the
// goroutine.
//
// Only for who waits for the sound card. Handing a frame to a goroutine that
// has a thread of its own takes the system's scheduler, twice for each call
// into the codec: with the sender and the codec on such threads too, one frame
// in twenty took 6 to 14 ms to get through on a busy computer, not 1 to 5, and
// the microphone's queue filled up.
func soundThread() {
	runtime.LockOSThread()
	C.clack_sound_thread()
}
