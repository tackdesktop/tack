package composer

import (
	"slices"
	"sync"
	"weak"
)

// liveEdits are the messages being changed. It holds them weakly: a view may
// drop one without Save or Cancel.
var liveEdits struct {
	sync.Mutex
	l []weak.Pointer[Composer]
}

func noteEdit(c *Composer) {
	liveEdits.Lock()
	defer liveEdits.Unlock()
	liveEdits.l = append(slices.DeleteFunc(liveEdits.l, editOver), weak.Make(c))
}

func editOver(p weak.Pointer[Composer]) bool { c := p.Value(); return c == nil || c.Done() }

// HalfDone is whether somebody is in the middle of what isn't kept as a draft:
// changing a message, or recording one. UI goroutine.
func HalfDone() bool {
	livePops.Lock()
	recording := len(livePops.m) > 0
	livePops.Unlock()
	liveEdits.Lock()
	defer liveEdits.Unlock()
	liveEdits.l = slices.DeleteFunc(liveEdits.l, editOver)
	return recording || len(liveEdits.l) > 0
}
