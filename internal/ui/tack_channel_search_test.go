package ui

import (
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/ui/theme"
)

// Search in a channel in Portuguese, in a small window: its title says "em" once, and the way
// to the whole search is there to the end, on a line of its own.
func TestTackSearchInChannel(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1000, 680), 2)
	SetAppName("Tack")
	defer SetAppName("Clack")
	e.openChannel(ids["alertas"])
	e.a.OpenSearchInChannel(ids["alertas"])
	e.settle(300 * time.Millisecond)
	var cut []string
	theme.CutHook = func(s string, _ int) { cut = append(cut, s) }
	defer func() { theme.CutHook = nil }()
	drawn := e.drawnFrame()
	if slices.Contains(drawn, "Buscar em") {
		t.Errorf("the title says \"Buscar em em\": %q", drawn)
	}
	if !slices.ContainsFunc(drawn, func(s string) bool { return strings.HasPrefix(s, "Ir para a busca completa") }) {
		t.Errorf("there is no way to the whole search: %q", drawn)
	}
	for _, c := range cut {
		if strings.HasPrefix(c, "Ir para a busca") {
			t.Errorf("%q is cut", c)
		}
	}
	e.a.Toast("Clack isn't keeping a log file on this computer")
	if got := e.a.toast.text; strings.Contains(got, "Clack") {
		t.Errorf("a toast has the name of another app: %q", got)
	}
}
