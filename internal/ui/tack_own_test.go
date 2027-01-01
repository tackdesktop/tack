package ui

import (
	"image"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/ui/theme"
)

func TestTackOwnNotes(t *testing.T) {
	e, _, _ := tackWindow(t, "pt-BR", image.Pt(1200, 800), 1)
	drawn := func() string {
		var all []string
		theme.DrawHook = func(s string) { all = append(all, s) }
		defer func() { theme.DrawHook = nil }()
		e.settle(300 * time.Millisecond)
		return strings.Join(all, "\n")
	}
	self := e.a.Core().Self().ID
	for _, c := range e.a.Core().RecentSnapshot().Convs {
		if c.User == self {
			e.openChannel(c.ID)
		}
	}
	e.until("the notes' introduction", 10*time.Second, func() bool { return strings.Contains(drawn(), "Ver perfil") })
	if strings.Contains(drawn(), "Editar perfil") {
		t.Error("the viewer's own notes offer to change a profile that is the company's")
	}
}
