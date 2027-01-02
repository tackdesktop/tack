package ui

import (
	"image"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/ui/aloud"
)

// Buttons that are only a picture have a name for who can't see it: the one that empties
// the sidebar's filter, the boxes of Activity's rows, the bar of a saved message.
func TestTackButtonNames(t *testing.T) {
	e, _, _ := tackWindow(t, "pt-BR", image.Pt(1440, 900), 1)
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	named := func(what string) (n int, kind aloud.Kind, at image.Rectangle) {
		e.drawnFrame()
		for _, it := range aloud.Read(&e.r, e.size) {
			if it.Name == what {
				n, kind, at = n+1, it.Kind, it.At
			}
		}
		return
	}
	f := &e.a.sidebar.filter
	f.ed.SetText("ana")
	e.settle(500 * time.Millisecond)
	if n, _, _ := named("Limpar"); n != 1 {
		t.Errorf("%d buttons empty the filter", n)
	}
	f.ed.SetText("")
	e.a.Navigate("activity")
	e.settle(2 * time.Second)
	n, _, at := named("Selecionar tudo")
	if n != 1 {
		t.Fatalf("%d boxes pick all of Activity", n)
	}
	e.click(at.Min.Add(at.Size().Div(2)))
	e.settle(700 * time.Millisecond)
	if n, kind, _ := named("Selecionar item para alterações em massa"); n == 0 || kind != aloud.Check {
		t.Errorf("%d rows of Activity have their box, of kind %v", n, kind)
	}
}
