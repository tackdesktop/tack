package popups

import (
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/i18n"
)

// The search's dates in the app's language: the date filter's chip and the
// quick switcher's message cards had English words and months.
func TestSearchDatesInPortuguese(t *testing.T) {
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	i18n.SetLocale("pt-BR", nil)
	defer i18n.SetLocale(i18n.EnUS, nil)
	for _, c := range []struct{ after, before, on, want string }{
		{"", "", "2026-12-28", "Hoje"},
		{"", "", "2026-12-27", "Ontem"},
		{"2026-12-21", "2026-12-29", "", "Últimos 7 dias"},
		{"2026-11-28", "2026-12-29", "", "Últimos 30 dias"},
		{"", "2026-12-29", "", "Qualquer data"},
		{"", "", "2026-02-05", "Em 5 fev, 2026"},
		{"2026-02-05", "", "", "Depois de 5 fev, 2026"},
		{"2026-02-04", "2026-04-11", "", "5 fev - 10 abr"},
	} {
		if got := srDateLabel(c.after, c.before, c.on, now); got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}
	for d, want := range map[time.Time]string{
		now:                   "Hoje",
		now.AddDate(0, 0, -1): "Ontem",
		time.Date(2026, 2, 5, 9, 0, 0, 0, time.UTC): "5 fev",
		time.Date(2024, 2, 5, 9, 0, 0, 0, time.UTC): "5 fev, 2024",
	} {
		if got := srShortDay(d, now); got != want {
			t.Errorf("%v: %q, want %q", d, got, want)
		}
	}
}
