package huddleui

import (
	"testing"

	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/i18n"
)

func TestSourceName(t *testing.T) {
	i18n.Use("pt-BR", nil)
	t.Cleanup(func() { i18n.Use(i18n.EnUS, nil) })
	for _, c := range []struct{ id, name, want string }{
		{"screen:1:0", "Entire Screen", "Tela inteira"},
		{"screen:2:0", "Screen 2", "Tela 2"},
		{"window:7:3", "Screen 2", "Screen 2"}, // its title
	} {
		if got := sourceName(huddle.ShareSource{ID: c.id, Name: c.name}); got != c.want {
			t.Errorf("%s %q is %q", c.id, c.name, got)
		}
	}
}
