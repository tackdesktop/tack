package theme

// ringed is whether something drew its own focus ring since the last TakeRinged.
var ringed bool

// Ringed says that what has the focus drew the ring of it.
func Ringed() { ringed = true }

// TakeRinged reports whether something did since the last call.
func TakeRinged() bool {
	was := ringed
	ringed = false
	return was
}
