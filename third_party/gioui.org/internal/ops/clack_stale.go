package ops

import (
	"os"
	"sync/atomic"
)

// Clack patch 70 (CLACK_PATCHES.md): a macro is a range of an Ops' data,
// and a Reset of that Ops rewrites the range. A CallOp kept past it used to
// be read from the middle of whatever was there: a wrong drawing at best,
// else a panic in the GPU's reader, which ends the app. A call now carries
// its Ops' version, and one that no longer matches draws nothing.

// StrictCalls (CLACK_STRICT_OPS=1, CI's tests) makes a stale call panic
// where it's found instead.
var StrictCalls = os.Getenv("CLACK_STRICT_OPS") != ""

var staleHook atomic.Pointer[func(adding bool)]

// OnStale sets what is told of a stale call (op.OnStaleCall).
func OnStale(f func(adding bool)) {
	if f == nil {
		staleHook.Store(nil)
		return
	}
	staleHook.Store(&f)
}

func stale(adding bool) {
	if StrictCalls {
		if adding {
			panic("op: a recording is added after its Ops was reset")
		}
		panic("op: a recording's Ops was reset before the frame that calls it was read")
	}
	if f := staleHook.Load(); f != nil {
		(*f)(adding)
	}
}

// Version counts o's Resets.
func (o *Ops) Version() uint32 { return o.version }

// Stale reports whether a macro recorded at version and ending at end is
// no longer in o.
func (o *Ops) Stale(version uint32, end PC) bool {
	return o.version != version || int(end.data) > len(o.data) || int(end.refs) > len(o.refs)
}
