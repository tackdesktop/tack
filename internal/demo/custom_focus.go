package demo

import (
	"net/url"
	"strconv"
	"time"
)

// Focus mode in another service (Tack). Slack's server pauses notifications when the client
// turns it on (users.prefs.set focus_mode_expiration_ts), and ends the pause when it turns it
// off. Here the service is asked for the pause, so that it holds on every device, and when the
// pause is ended there focus mode is over here.

const (
	focusPref    = "focus_mode_expiration_ts"
	focusForever = 9999999999
	// focusLasts is the pause asked for when focus mode has no end: no service takes that.
	// It is asked for again before it ends (FocusForever).
	focusLasts = 7 * 24 * time.Hour
)

// focusEnds is when focus mode ends, in Unix seconds; 0 when it is off.
func (w *World) focusEnds() int64 {
	var at int64
	switch v := w.fs.Prefs()[focusPref].(type) {
	case int:
		at = int64(v)
	case int64:
		at = v
	case float64:
		at = int64(v)
	case string:
		at, _ = strconv.ParseInt(v, 10, 64)
	}
	if at <= time.Now().Unix() {
		return 0
	}
	return at
}

// FocusForever is whether focus mode is on until the viewer turns it off.
func (w *World) FocusForever() bool { return w.focusEnds() == focusForever }

// focusMode pauses for the focus mode being turned on, or ends its pause. ok is whether the
// service took it.
func (w *World) focusMode(s Settings, f url.Values) (ok bool) {
	at, _ := strconv.ParseInt(f.Get("value"), 10, 64)
	var until time.Time
	switch {
	case at == focusForever:
		until = time.Now().Add(focusLasts)
	case at > time.Now().Unix():
		until = time.Unix(at, 0)
	case w.focusEnds() == 0:
		return true // it is off: a pause there may be isn't its
	}
	if s != nil && s.Snooze(until) != nil {
		return false
	}
	w.paused(until)
	return true
}

// FocusCalendar is the preference that has focus mode come with the calendar's focus time.
const FocusCalendar = "tack_focus_calendar"

// FollowsFocus is whether focus mode is to come with the calendar's focus time, and isn't on.
func (w *World) FollowsFocus() bool {
	on, _ := w.fs.Prefs()[FocusCalendar].(bool)
	return on && w.focusEnds() == 0
}

// FocusAlong turns focus mode on until a time (zero: until FocusOver) with the service's own
// focus time, which has paused everything there.
func (w *World) FocusAlong(until time.Time) {
	at := int64(focusForever)
	pause := time.Now().Add(focusLasts)
	if !until.IsZero() {
		at, pause = until.Unix(), until
	}
	w.fs.SetPrefs(map[string]any{focusPref: int(at)})
	w.fs.Push(map[string]any{"type": "pref_change", "name": focusPref, "value": at})
	w.paused(pause)
}

// FocusOver turns focus mode off, and with it what it paused.
func (w *World) FocusOver() {
	if w.focusEnds() == 0 {
		return
	}
	w.fs.SetPrefs(map[string]any{focusPref: 0})
	w.fs.Push(map[string]any{"type": "pref_change", "name": focusPref, "value": 0})
	w.mu.Lock()
	paused := time.Until(w.snooze) > 0
	w.snooze = time.Time{}
	w.mu.Unlock()
	if paused {
		w.fs.Push(map[string]any{"type": "dnd_updated", "user": SelfID, "dnd_status": w.snoozeStatus()})
	}
}
