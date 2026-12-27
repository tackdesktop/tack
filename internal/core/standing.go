package core

import (
	"time"

	"github.com/some-du6e/clack/internal/i18n"
)

// Standing is what a viewer can choose where the service has more than
// Slack's active and away (Tack's Teams).
type Standing struct {
	// State is Available, Busy, DoNotDisturb, BeRightBack, Away or Offline;
	// "" leaves it to the service.
	State string
	Until time.Time // when the choice ends
	Place string    // where they work today: "office", "remote" or ""
}

// StandingName is a state's name on a menu.
func StandingName(state string) string {
	switch state {
	case "DoNotDisturb":
		return i18n.Own("Do not disturb", "Não incomodar")
	case "BeRightBack":
		return i18n.Own("Be right back", "Volto logo")
	case "Away":
		return i18n.Own("Appear away", "Aparecer ausente")
	case "Offline":
		return i18n.Own("Appear offline", "Aparecer offline")
	case "Available":
		return i18n.Own("Available", "Disponível")
	case "Busy":
		return i18n.Own("Busy", "Ocupado")
	case "":
		return i18n.Own("Automatic", "Automático")
	}
	return state
}

// StandingStates are the choices, in Teams' order.
var StandingStates = []string{"Available", "Busy", "DoNotDisturb", "BeRightBack", "Away", "Offline"}

// StandingSpan is how long a choice may last.
type StandingSpan struct {
	Name, Portuguese string
	End              func(now time.Time) time.Time
}

// StandingSpans are the lengths a menu offers.
var StandingSpans = []StandingSpan{
	{"30 minutes", "30 minutos", func(t time.Time) time.Time { return t.Add(30 * time.Minute) }},
	{"1 hour", "1 hora", func(t time.Time) time.Time { return t.Add(time.Hour) }},
	{"2 hours", "2 horas", func(t time.Time) time.Time { return t.Add(2 * time.Hour) }},
	{"Today", "Hoje", func(t time.Time) time.Time {
		y, m, d := t.Date()
		return time.Date(y, m, d, 23, 59, 59, 0, t.Location())
	}},
	{"This week", "Esta semana", func(t time.Time) time.Time {
		y, m, d := t.Date()
		return time.Date(y, m, d+(7-int(t.Weekday()))%7, 23, 59, 59, 0, t.Location())
	}},
}
