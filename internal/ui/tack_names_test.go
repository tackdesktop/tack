package ui

import (
	"fmt"
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/ui/aloud"
	"github.com/some-du6e/clack/internal/ui/popups"
)

// Everything that can be pressed has words for a screen reader, whatever the size of the
// window leaves of it on the screen.
func TestTackNamesOfButtons(t *testing.T) {
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	for _, size := range []image.Point{{1280, 800}, {760, 620}} {
		t.Run(fmt.Sprint(size.X), func(t *testing.T) {
			e, _, ids := tackWindow(t, "pt-BR", size, 1)
			a := e.a
			named := func(where string) {
				t.Helper()
				e.settle(400 * time.Millisecond)
				all := aloud.Read(&e.r, e.size)
				if len(all) == 0 {
					t.Errorf("%s: nothing to read", where)
				}
				for _, it := range all {
					holds := func(f aloud.Item) bool { return f.Kind == aloud.Field && f.At.In(it.At) && f.At != it.At }
					if it.Name == "" && it.At.Dx() > 14 && !slices.ContainsFunc(all, holds) { // not a scrollbar, nor the box of a field
						t.Errorf("%s: no words for the one at %v", where, it.At)
					}
				}
			}
			saying := func(what ...string) {
				t.Helper()
				for _, w := range what {
					if !slices.ContainsFunc(aloud.Read(&e.r, e.size), func(it aloud.Item) bool { return it.Name == w }) {
						t.Errorf("nobody says %q", w)
					}
				}
			}
			for _, id := range a.data.core.S.ConvIDs() {
				cv, _ := a.data.core.Conv(id)
				if u, ok := a.data.core.User(cv.User); ok && strings.HasPrefix(u.RealName, "Bruno") {
					e.openChannel(id)
					named("a direct message")
				}
			}
			for _, p := range []string{"activity", "threads", "later", "dms", "files", "huddles"} {
				a.Navigate(p)
				named(p)
			}
			e.openChannel(ids["deploys"])
			e.settle(300 * time.Millisecond)
			if size.X > 1000 { // a section folded
				for _, it := range aloud.Read(&e.r, e.size) {
					if it.Name == "Plantão" {
						e.click(it.At.Min.Add(it.At.Size().Div(2)))
						e.settle(300 * time.Millisecond)
						break
					}
				}
				saying("Plantão, recolhida")
			}
			day := time.Date(2027, 3, 10, 9, 0, 0, 0, time.Local)
			a.ShowOverlay(popups.NewDatePicker(a, image.Rect(300, 200, 400, 230), day, day, func(time.Time) {}))
			named("the calendar")
			saying("Mês anterior", "Próximo mês", "Ano anterior", "Próximo ano")
			a.closeOverlays()
		})
	}
}
