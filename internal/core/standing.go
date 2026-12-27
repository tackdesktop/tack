package core

import "time"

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
		return "Do not disturb"
	case "BeRightBack":
		return "Be right back"
	case "Away":
		return "Appear away"
	case "Offline":
		return "Appear offline"
	case "":
		return "Automatic"
	}
	return state
}

// StandingStates are the choices, in Teams' order.
var StandingStates = []string{"Available", "Busy", "DoNotDisturb", "BeRightBack", "Away", "Offline"}

// StandingSpan is how long a choice may last.
type StandingSpan struct {
	Name string
	End  func(now time.Time) time.Time
}

// StandingSpans are the lengths a menu offers.
var StandingSpans = []StandingSpan{
	{"30 minutes", func(t time.Time) time.Time { return t.Add(30 * time.Minute) }},
	{"1 hour", func(t time.Time) time.Time { return t.Add(time.Hour) }},
	{"2 hours", func(t time.Time) time.Time { return t.Add(2 * time.Hour) }},
	{"Today", func(t time.Time) time.Time {
		y, m, d := t.Date()
		return time.Date(y, m, d, 23, 59, 59, 0, t.Location())
	}},
	{"This week", func(t time.Time) time.Time {
		y, m, d := t.Date()
		return time.Date(y, m, d+(7-int(t.Weekday()))%7, 23, 59, 59, 0, t.Location())
	}},
}
