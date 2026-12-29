package ui

import (
	"bytes"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/op"

	"github.com/some-du6e/clack/internal/fakeslack"
)

// relayout draws the window on route from, then goes to route to in the
// middle of the frame as a click does: App.Run clears the window's list and
// lays out again at the same time (gtx.Now), so nothing recorded in the
// first pass may be used in the second.
func (e *perfEnv) relayout(from, to Route) {
	a := e.a
	if a.router.Current() != from {
		a.router.Push(from)
	}
	e.frame()
	a.drain()
	e.now = time.Now()
	gtx := e.context()
	a.beginFullFrame()
	a.frame(gtx)
	a.router.Push(to)
	gtx = e.context()
	a.beginFullFrame()
	a.frame(gtx)
	a.noteFullFrame(e.size, gtx.Metric, app.Insets{}, false)
	e.r.Frame(&e.ops) // reads every op, as the GPU does
}

// TestClickNavigatesMidFrame goes from each page to each other in the middle
// of a frame. With CLACK_STRICT_OPS (CI) a drawing kept from the pass before
// panics where it's used; without, it's counted.
func TestClickNavigatesMidFrame(t *testing.T) {
	sz := fakeslack.Small
	sz.Unreads = true
	fs, err := fakeslack.Start(sz)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fs.Close() })
	e := startEnv(t, fs, t.TempDir())
	e.waitReady()
	stale := map[string]bool{}
	op.OnStaleCall(func(adding bool) {
		where := "reset after it was added"
		if adding {
			where = staleCaller()
		}
		stale[where] = true
	})
	t.Cleanup(func() { op.OnStaleCall(nil) })

	ch := string(e.a.router.Current())
	if e.a.router.Current().Page() != "c" {
		t.Fatalf("starts on %q, want a conversation", ch)
	}
	pages := []Route{Route(ch), "activity", "dms", "threads", "unreads", "drafts", "later", "files", "people", "calendar"}
	for _, p := range pages {
		e.a.router.Push(p)
		e.settle(150 * time.Millisecond)
	}
	for _, from := range pages {
		for _, to := range pages {
			e.relayout(from, to)
			e.frame()
			for where := range stale {
				t.Errorf("%s to %s: a drawing of the pass before: %s", from, to, where)
			}
			clear(stale)
		}
	}
}

// TestStaleCallIsLoggedOnce: the log says where, once.
func TestStaleCallIsLoggedOnce(t *testing.T) {
	if os.Getenv("CLACK_STRICT_OPS") != "" {
		t.Skip("CLACK_STRICT_OPS makes it panic")
	}
	var b bytes.Buffer
	was := log.Writer()
	log.SetOutput(&b)
	defer log.SetOutput(was)
	noteStaleCalls()
	defer op.OnStaleCall(nil)
	var o op.Ops
	c := op.Record(&o).Stop()
	o.Reset()
	for range 3 {
		c.Add(&o)
	}
	if s := b.String(); strings.Count(s, "left out a drawing") != 1 || !strings.Contains(s, "ui.TestStaleCallIsLoggedOnce:") {
		t.Errorf("logged %q, want one line naming the caller", s)
	}
}
