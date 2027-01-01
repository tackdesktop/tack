package views

import (
	"image"
	"runtime"
	"testing"

	"gioui.org/layout"

	"github.com/some-du6e/clack/internal/ui/composer"
)

// A draft being changed here would be lost by a restart; one that was saved, or whose change
// was given up, wouldn't, though something may still hold its field.
func TestDraftsEditUnkept(t *testing.T) {
	app, _ := vkFake(t, nil)
	d := NewDrafts(newKBHost(app, false))
	e := &vaEnv{size: image.Pt(1000, 900)}
	e.draw = func(gtx layout.Context) { d.Layout(gtx) }
	e.until(t, "drafts", func() bool { return len(d.drafts) == 1 })
	runtime.GC() // what other tests left
	is := func(what string, want bool) {
		t.Helper()
		if got := composer.HalfDone(); got != want {
			t.Errorf("%s: something would be lost is %v", what, got)
		}
	}
	var fields []*composer.Editor
	open := func() *composer.Editor {
		d.startEdit(&d.drafts[0])
		e.frame()
		fields = append(fields, d.edit.ed)
		return d.edit.ed
	}
	open()
	is("open, and as it was", false)
	d.edit.ed.InsertText("duas horas de texto ")
	is("written", true)
	d.closeEdit()
	is("given up", false)
	open().InsertText("mais texto ")
	d.saveEdit()
	e.until(t, "the save", func() bool { return d.edit == nil })
	is("saved", false)
	runtime.KeepAlive(fields)
}
