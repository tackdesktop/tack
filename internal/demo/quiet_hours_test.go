package demo

import (
	"testing"
	"time"
)

func TestQuietHours(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, time.Local)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	every := map[string]string{"dnd_enabled": "true", "dnd_days": "every_day", "dnd_end_hour": "08:00", "dnd_start_hour": "22:00"}
	week := map[string]string{"dnd_enabled": "true", "dnd_days": "weekdays", "dnd_end_hour": "09:00", "dnd_start_hour": "18:00"}
	custom := map[string]string{"dnd_enabled": "true", "dnd_days": "custom",
		"dnd_enabled_monday": "partial", "dnd_before_monday": "10:00", "dnd_after_monday": "23:59",
		"dnd_enabled_tuesday": "all_day", "dnd_enabled_wednesday": "disabled", "dnd_enabled_thursday": "disabled",
		"dnd_enabled_friday": "disabled", "dnd_enabled_saturday": "disabled", "dnd_enabled_sunday": "disabled"}
	late := map[string]string{"dnd_enabled": "true", "dnd_days": "every_day", "dnd_end_hour": "14:00", "dnd_start_hour": "02:00"}
	for name, c := range map[string]struct {
		prefs         map[string]string
		now, from, to string // from empty: no pause
	}{
		"off":              {map[string]string{"dnd_end_hour": "08:00"}, "2026-12-28 03:00", "", ""},
		"night":            {every, "2026-12-28 03:00", "2026-12-27 22:00", "2026-12-28 08:00"},
		"day, the next":    {every, "2026-12-28 12:00", "2026-12-28 22:00", "2026-12-29 08:00"},
		"evening":          {every, "2026-12-28 22:00", "2026-12-28 22:00", "2026-12-29 08:00"},
		"weekend":          {week, "2026-12-26 12:00", "2026-12-25 18:00", "2026-12-28 09:00"},
		"past midnight":    {late, "2026-12-28 01:00", "2026-12-28 02:00", "2026-12-28 14:00"},
		"custom monday":    {custom, "2026-12-28 09:00", "2026-12-23 00:00", "2026-12-28 10:00"},
		"custom, two days": {custom, "2026-12-28 12:00", "2026-12-30 00:00", "2027-01-04 10:00"},
	} {
		from, to, ok := quietPrefs(func(k string) string { return c.prefs[k] }).quiet(at(c.now))
		if c.from == "" {
			if ok {
				t.Errorf("%s: a pause from %v to %v", name, from, to)
			}
			continue
		}
		if !ok || !from.Equal(at(c.from)) || !to.Equal(at(c.to)) {
			t.Errorf("%s: %v to %v (%v), want %s to %s", name, from, to, ok, c.from, c.to)
		}
	}
}

// The viewer's notifications are paused by their hand or within their hours, and not by
// hours that come later.
func TestPaused(t *testing.T) {
	w := newTestWorld(t).w
	now := time.Now()
	hours := func(from, to time.Time) {
		w.fs.SetPrefs(map[string]any{"dnd_enabled": "true", "dnd_days": "every_day", "dnd_start_hour": from.Format("15:04"), "dnd_end_hour": to.Format("15:04")})
	}
	if hours(now.Add(-time.Hour), now.Add(time.Hour)); !w.Paused() {
		t.Error("within the hours, and not paused")
	}
	if hours(now.Add(2*time.Hour), now.Add(3*time.Hour)); w.Paused() {
		t.Error("the hours are later, and paused")
	}
	w.Stand(false, now.Add(time.Hour))
	if !w.Paused() {
		t.Error("paused by hand, and not paused")
	}
	w.Stand(false, now.Add(-time.Minute))
	if w.Paused() {
		t.Error("the pause is over, and paused")
	}
}
