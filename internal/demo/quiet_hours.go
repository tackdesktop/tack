package demo

import (
	"strings"
	"time"
)

// Quiet hours: Preferences > Availability says when notifications may come,
// and dnd.info answers with the pause that is on, or comes next.

// quietOver is the preference with the end of the pause that was ended before it.
const quietOver = "tack_quiet_over"

// quietPrefs reads the schedule's preferences.
type quietPrefs func(name string) string

// allowed is when notifications may come on day (its midnight), if at all.
func (p quietPrefs) allowed(day time.Time) (from, to time.Time, ok bool) {
	start, end := p("dnd_end_hour"), p("dnd_start_hour") // a pause's end is where they start
	name := strings.ToLower(day.Weekday().String())
	switch p("dnd_days") {
	case "weekdays":
		if d := day.Weekday(); d == time.Saturday || d == time.Sunday {
			return from, to, false
		}
	case "custom":
		switch p("dnd_enabled_" + name) {
		case "disabled":
			return from, to, false
		case "all_day":
			return day, day.AddDate(0, 0, 1), true
		case "partial":
			start, end = p("dnd_before_"+name), p("dnd_after_"+name)
		}
	}
	at := func(s string) (time.Time, bool) {
		t, err := time.Parse("15:04", s)
		return time.Date(day.Year(), day.Month(), day.Day(), t.Hour(), t.Minute(), 0, 0, day.Location()), err == nil
	}
	from, ok1 := at(start)
	to, ok2 := at(end)
	if !ok1 || !ok2 {
		return day, day.AddDate(0, 0, 1), true
	}
	if end == "23:59" {
		to = to.Add(time.Minute)
	}
	if !to.After(from) { // past midnight
		to = to.AddDate(0, 0, 1)
	}
	return from, to, true
}

// quiet is the pause that is on at now, or the next one. ok is false when
// there is none.
func (p quietPrefs) quiet(now time.Time) (from, to time.Time, ok bool) {
	if p("dnd_enabled") != "true" {
		return from, to, false
	}
	y, m, d := now.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	open := time.Time{} // up to where they may come
	for i := -8; i <= 8; i++ {
		a, b, on := p.allowed(today.AddDate(0, 0, i))
		if !on {
			continue
		}
		if !open.IsZero() && a.After(open) && a.After(now) {
			return open, a, true
		}
		if b.After(open) {
			open = b
		}
	}
	if open.IsZero() { // never
		return today, today.AddDate(0, 0, 8), true
	}
	return from, to, false
}
