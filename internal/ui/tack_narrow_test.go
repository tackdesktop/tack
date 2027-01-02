package ui

import (
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/ui/aloud"
)

// In a small window, and in the smallest one at 150%, no button of a page is over another
// one, nor past the edge: the rows of filters take more lines (Slack's wrap).
func TestTackNarrowPages(t *testing.T) {
	for _, size := range []image.Point{{800, 600}, {1000, 680}, {533, 400}} {
		t.Run(fmt.Sprint(size.X), func(t *testing.T) {
			e, _, ids := tackWindow(t, "pt-BR", size, 1)
			aloud.Set(true)
			t.Cleanup(func() { aloud.Set(false) })
			pages := []string{"dms", "activity", "saved", "later", "threads", "drafts", "huddles", "unreads", "files", "calendar",
				"directories?tab=people", "directories?tab=channels", "directories?tab=groups", "search?q=deploy"}
			for name, id := range ids {
				if name == "engenharia-geral" || name == "App da loja" {
					pages = append(pages, "c/"+id)
				}
			}
			for _, page := range pages {
				e.a.Navigate(page)
				e.settle(1500 * time.Millisecond)
				e.drawnFrame()
				var all []aloud.Item
				for _, it := range aloud.Read(&e.r, e.size) {
					if strings.HasPrefix(page, "c/") && it.At.Min.Y > 110 && it.At.Max.Y < size.Y-150 {
						continue // the messages, that go under the day and the toolbar
					}
					if it.Kind == aloud.Button || it.Kind == aloud.Check || it.Kind == aloud.Choice {
						all = append(all, it)
					}
				}
				for i, a := range all {
					if a.At.Max.X > size.X || a.At.Min.X < 0 {
						t.Errorf("%s: %q is at %v, past the window", page, a.Name, a.At)
					}
					for _, b := range all[i+1:] {
						if o := a.At.Intersect(b.At); o.Dx() > 1 && o.Dy() > 1 && !a.At.In(b.At) && !b.At.In(a.At) {
							t.Errorf("%s: %q at %v and %q at %v are over each other", page, a.Name, a.At, b.Name, b.At)
						}
					}
				}
			}
		})
	}
}
