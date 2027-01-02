package theme

import "sync/atomic"

// ringed is whether something drew its own focus ring since the last TakeRinged; the
// huddle's windows draw theirs too.
var ringed atomic.Bool

// Ringed says that what has the focus drew the ring of it.
func Ringed() { ringed.Store(true) }

// TakeRinged reports whether something did since the last call.
func TakeRinged() bool { return ringed.Swap(false) }
