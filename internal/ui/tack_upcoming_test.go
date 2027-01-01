package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/agenda"
	"github.com/some-du6e/clack/internal/ui/views"
)

// The Huddles page has the calendar's next calls: when each is, a button that
// counts the last ten minutes, who goes, and the way to the rest.
func TestUpcomingHuddles(t *testing.T) {
	e, src, shot := calendarEnv(t, false)
	at := func(h, m int) {
		now := time.Date(2026, 12, 28, h, m, 0, 0, time.Local)
		views.CalendarNow = func() time.Time { return now }
	}
	at(13, 53)
	e.a.Navigate("huddles")
	seen := func(what string) bool { return strings.Contains(strings.Join(e.drawnFrame(), "\n"), what) }
	e.until("the section", 15*time.Second, func() bool { return seen("Próximos") })
	e.until("the count", 5*time.Second, func() bool { return seen("Começa em 7 min") })
	e.settle(500 * time.Millisecond)
	shot("upcoming-soon")
	for _, w := range []string{"Planejamento da semana", "29 de dezembro", "Ver todos os eventos da sua agenda"} {
		if !seen(w) {
			t.Errorf("no %q", w)
		}
	}
	if seen("Entrevista") { // the fourth
		t.Error("more than three")
	}
	at(13, 59)
	e.a.views["huddles"].(*views.Huddles).CalendarChanged()
	at(14, 1) // it is the viewer's own
	e.settle(300 * time.Millisecond)
	if !seen("Iniciar huddle") || seen("Começa em") {
		t.Errorf("started: %s", e.drawnFrame())
	}
	shot("upcoming-now")

	// nothing in the days to come: a meeting is offered
	empty := &emptyAgenda{writableAgenda: src}
	e.a.views["huddles"].(*views.Huddles).Upcoming(empty)
	e.a.views["huddles"].(*views.Huddles).CalendarChanged()
	e.until("the offer", 5*time.Second, func() bool { return seen("Nada agendado ainda") })
	e.settle(300 * time.Millisecond)
	shot("upcoming-none")
}

type emptyAgenda struct{ *writableAgenda }

func (*emptyAgenda) Between(from, to time.Time) ([]agenda.Event, bool, error) { return nil, true, nil }
