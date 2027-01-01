package ui

import (
	"image"
	"slices"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/popups"
)

// A conversation between two has the row about its person when they aren't available, in the
// sidebar's menu and the header's, and it says what it does next.
func TestTackAwait(t *testing.T) {
	e, s, _ := tackWindow(t, "pt-BR", image.Pt(1200, 800), 1)
	a := e.a
	var ch, who string
	e.until("somebody who isn't available", 20*time.Second, func() bool {
		for _, c := range a.model().Convs {
			if can, _ := a.Core().Awaits.State(c.User); c.Kind == "im" && can {
				ch, who = c.ID, c.User
				return true
			}
		}
		return false
	})
	ask, not := i18n.L("Notify me when available"), i18n.L("Don't notify me when available")
	if ask == "Notify me when available" || not == "Don't notify me when available" {
		t.Fatal("they are in English")
	}
	has := func(items []popups.MenuItem, label string) func() {
		t.Helper()
		i := slices.IndexFunc(items, func(m popups.MenuItem) bool { return m.Key == "await" })
		if i < 0 || items[i].Label != label {
			t.Fatalf("no %q among %+v", label, items)
		}
		return items[i].Do
	}
	side := func() []popups.MenuItem {
		return popups.ChannelMenuItems(a.sbMenuInfo(a.model().conv(ch), false), func(key string) func() { return a.sbMenuDo(ch, key) })
	}
	has(side(), ask)()
	if !s.World.Awaited(who) {
		t.Error("it isn't asked")
	}
	has(popups.NewChannelMenu(a, image.Point{}, ch).Items(), not)()
	if s.World.Awaited(who) {
		t.Error("it is asked still")
	}
	has(side(), ask)
	for _, c := range a.model().Convs {
		if c.Kind != "im" && a.sbMenuInfo(c, false).Await != "" {
			t.Errorf("a row about somebody in %s, a %s", c.Name, c.Kind)
		}
	}
}
