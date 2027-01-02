package ui

import (
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"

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
				for what, where := range misplaced(aloud.Read(&e.r, e.size), size, strings.HasPrefix(page, "c/")) {
					t.Errorf("%s: %s, %s", page, what, where)
				}
			}
		})
	}
}

// A card of the page of huddles has the person's name, also where two of them share a narrow
// page: the button that only shows under the pointer doesn't take its room.
func TestTackNarrowHuddleCards(t *testing.T) {
	e, _, _ := tackWindow(t, "pt-BR", image.Pt(820, 600), 1)
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	e.a.Navigate("huddles")
	e.settle(1500 * time.Millisecond)
	card := func() (at image.Rectangle, name string) {
		e.drawnFrame()
		for _, it := range aloud.Read(&e.r, e.size) {
			if it.Kind == aloud.Button && it.At.Dx() > 150 && it.At.Dx() < 300 && it.At.Dy() > 120 && it.At.Min.X > 240 {
				return it.At, it.Name
			}
		}
		return
	}
	at, name := card()
	if !strings.Contains(name, "Ana Modelo") {
		t.Fatalf("the card at %v is %q", at, name)
	}
	e.move(f32.Pt(float32(at.Min.X+20), float32(at.Min.Y+20)))
	e.settle(300 * time.Millisecond)
	if over, name := card(); over != at || !strings.Contains(name, "Iniciar") {
		t.Errorf("with the pointer on it, it goes from %v to %v and is %q", at, over, name)
	}
}

// misplaced is the buttons that are over each other or past the edge of the window, with where
// they are. What is among the messages of a conversation isn't looked at: it goes under the
// day and the toolbar.
func misplaced(all []aloud.Item, size image.Point, conversation bool) map[string]string {
	var on []aloud.Item
	for _, it := range all {
		if conversation && it.At.Min.Y > 110 && it.At.Max.Y < size.Y-150 {
			continue
		}
		if it.Kind == aloud.Button || it.Kind == aloud.Check || it.Kind == aloud.Choice {
			on = append(on, it)
		}
	}
	out := map[string]string{}
	for i, a := range on {
		if a.At.Max.X > size.X || a.At.Min.X < 0 {
			out[fmt.Sprintf("%q past the edge", a.Name)] = fmt.Sprint(a.At)
		}
		for _, b := range on[i+1:] {
			if o := a.At.Intersect(b.At); o.Dx() > 1 && o.Dy() > 1 && !a.At.In(b.At) && !b.At.In(a.At) {
				out[fmt.Sprintf("%q over %q", a.Name, b.Name)] = fmt.Sprint(a.At, b.At)
			}
		}
	}
	return out
}
