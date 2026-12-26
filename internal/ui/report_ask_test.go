package ui

import (
	"testing"

	"github.com/some-du6e/clack/internal/ui/popups"
)

type fakeReports struct{ asked, on bool }

func (f *fakeReports) Asked() bool       { return f.asked }
func (f *fakeReports) On() bool          { return f.on }
func (f *fakeReports) Set(on bool) error { f.asked, f.on = true, on; return nil }
func (f *fakeReports) Host() string      { return "reports.example" }

// The question about reports comes once, only with something on screen, and
// never to somebody who answered. Showing it answers nothing.
func TestAskReports(t *testing.T) {
	a, _, _ := fakePrefsApp(t)
	shown := func() int {
		n := 0
		for _, o := range a.overlays {
			if _, ok := o.(*popups.Modal); ok {
				n++
			}
		}
		return n
	}
	before := shown()
	a.realFramed = true
	a.askReports()
	if shown() != before {
		t.Fatal("asked with nowhere to report to")
	}
	r := &fakeReports{asked: true}
	a.opts.Reports = r
	a.askReports()
	if shown() != before {
		t.Fatal("asked again after an answer")
	}
	r.asked, a.realFramed = false, false
	a.askReports()
	if shown() != before {
		t.Fatal("asked before the window had anything to show")
	}
	a.realFramed = true
	a.askReports()
	a.askReports()
	if shown() != before+1 {
		t.Fatalf("%d questions", shown()-before)
	}
	if r.asked || r.on {
		t.Error("showing the question answered it")
	}
}
