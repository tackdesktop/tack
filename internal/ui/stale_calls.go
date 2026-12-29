package ui

import (
	"fmt"
	"log"
	"runtime"
	"strings"
	"sync"

	"gioui.org/op"
)

// staleCalls are the places already logged by noteStaleCalls.
var staleCalls struct {
	sync.Mutex
	seen map[string]bool
}

// maxStaleCalls bounds what the log gets of them in a run.
const maxStaleCalls = 20

// noteStaleCalls logs, once per place, a drawing kept past the frame it was
// recorded in and used again (op.OnStaleCall). It is left out of the frame;
// until Gio patch 70 it was read from whatever the list held by then, which
// could end the app in the middle of a click.
func noteStaleCalls() {
	op.OnStaleCall(func(adding bool) {
		where := "after it was added"
		if adding {
			where = staleCaller()
		}
		staleCalls.Lock()
		defer staleCalls.Unlock()
		if staleCalls.seen[where] || len(staleCalls.seen) >= maxStaleCalls {
			return
		}
		if staleCalls.seen == nil {
			staleCalls.seen = map[string]bool{}
		}
		staleCalls.seen[where] = true
		log.Printf("ui: left out a drawing whose list was cleared: %s", where)
	})
}

// staleCaller is who added the drawing: the first functions outside Gio.
func staleCaller() string {
	var pcs [24]uintptr
	fs := runtime.CallersFrames(pcs[:runtime.Callers(3, pcs[:])])
	var out []string
	for len(out) < 4 {
		f, more := fs.Next()
		if f.Function != "" && !strings.HasPrefix(f.Function, "gioui.org/") {
			name := f.Function[strings.LastIndex(f.Function, "/")+1:]
			out = append(out, fmt.Sprintf("%s:%d", name, f.Line))
		}
		if !more {
			break
		}
	}
	return strings.Join(out, " < ")
}
