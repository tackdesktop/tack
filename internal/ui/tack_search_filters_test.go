package ui

import (
	"image"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"github.com/some-du6e/clack/internal/ui/popups"
)

// The search page's lists open at their pills, with the sidebar beside it too, and From
// finds somebody by name. With TACK_INLINE_SHOTS_DIR they are drawn.
func TestTackSearchFilters(t *testing.T) {
	e, _, _ := tackWindow(t, "pt-BR", image.Pt(1440, 900), 1)
	shot := func(name string) {
		if dir := os.Getenv("TACK_INLINE_SHOTS_DIR"); dir != "" {
			e.shotTo(t, dir, name)
		}
	}
	const search = Route("search?q=deploy")
	e.a.Navigate(string(search))
	query := func() string {
		v, ok := e.a.views[search].(*popups.SearchView)
		if !ok {
			return ""
		}
		return v.Query()
	}
	e.until("the results", 20*time.Second, func() bool {
		return slices.Contains(e.drawnFrame(), "Ordenado por ") || slices.Contains(e.drawnFrame(), "Ordenado por")
	})
	clock := time.Second
	opens := func(what string, at image.Point) image.Rectangle {
		t.Helper()
		e.clickAt(at, clock)
		clock += 2 * time.Second
		e.settle(300 * time.Millisecond)
		r, ok := e.a.overlays[len(e.a.overlays)-1].(interface{ Rect() image.Rectangle })
		if !ok {
			t.Fatalf("%s opens %T", what, e.a.overlays[len(e.a.overlays)-1])
		}
		if card := r.Rect(); at.X < card.Min.X || at.X > card.Max.X || card.Min.Y < at.Y || card.Min.Y > at.Y+40 {
			t.Errorf("%s, clicked at %v, opens at %v", what, at, card)
		}
		return r.Rect()
	}
	opens("the order", image.Pt(560, 146))
	e.press(key.NameEscape, 0)
	opens("More", image.Pt(1282, 110))
	shot("search-more")
	words := strings.Join(e.drawnFrame(), "|")
	for _, w := range []string{"Ação", "Na Atividade"} {
		if strings.Contains(words, w) {
			t.Errorf("More offers %s", w)
		}
	}
	e.press(key.NameEscape, 0)
	opens("From", image.Pt(590, 110))
	e.typeText("an")
	e.until("who is found", 5*time.Second, func() bool {
		n := 0 // in the sidebar, and in the list
		for _, w := range e.drawnFrame() {
			if w == "Ana Modelo" {
				n++
			}
		}
		return n == 2
	})
	shot("search-from")
	e.press(key.NameReturn, 0)
	e.until("the filter", 5*time.Second, func() bool {
		return strings.HasPrefix(query(), "deploy from:<@U") && slices.Contains(e.drawnFrame(), "De\u00a0Ana Modelo")
	})
}
