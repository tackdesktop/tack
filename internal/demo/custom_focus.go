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
	// focusUnder keeps when a pause that isn't focus mode's ends: one there was before it, or
	// asked for while it is on. Focus mode doesn't cut it short, and it goes on afterwards.
	focusUnder = "tack_focus_under"
	// focusAsked keeps until when focus mode had the service pause, which tells that from a pause
	// somebody asks for meanwhile, here or on another device.
	focusAsked = "tack_focus_asked"
	// focusAlong is on while focus mode is the calendar's: it goes when the calendar's does.
	focusAlong = "tack_focus_along"
)

// focusEnds is when focus mode ends, in Unix seconds; 0 when it is off.
func (w *World) focusEnds() int64 { return w.endsAt(focusPref) }

// endsAt is the time, in Unix seconds, that a preference keeps; 0 once it is past.
func (w *World) endsAt(name string) int64 {
	var at int64
	switch v := w.fs.Prefs()[name].(type) {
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
func (w *World) FocusForever() bool { return w.focusEnds() == focusForever && !w.FocusIsAlong() }

// FocusIsAlong is whether the focus mode that is on came with the calendar's focus time.
func (w *World) FocusIsAlong() bool {
	along, _ := w.fs.Prefs()[focusAlong].(bool)
	return along && w.focusEnds() > 0
}

// FocusAsks notes that focus mode is about to have the service pause until then. undo is for
// when the service doesn't take it.
func (w *World) FocusAsks(until time.Time) (undo func()) {
	before := w.endsAt(focusAsked)
	w.fs.SetPrefs(map[string]any{focusAsked: int(until.Unix())})
	return func() { w.fs.SetPrefs(map[string]any{focusAsked: int(before)}) }
}

// focusMode pauses for the focus mode being turned on, or ends its pause. ok is whether the
// service took it.
func (w *World) focusMode(s Settings, f url.Values) (ok bool) {
	at, _ := strconv.ParseInt(f.Get("value"), 10, 64)
	pause := func() time.Time {
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.snooze
	}
	// a pause there is here may have been ended on another device: it isn't to come back
	if r, ok := s.(interface{ ReadOwn() }); ok && at > time.Now().Unix() && w.focusEnds() == 0 && time.Until(pause()) > 0 {
		r.ReadOwn()
	}
	was, under, has := w.focusEnds() > 0, time.Time{}, pause()
	if ends := w.endsAt(focusUnder); was && ends > 0 {
		under = time.Unix(ends, 0)
	} else if !was && time.Until(has) > 0 {
		under = has
	}
	var until time.Time
	switch {
	case at == focusForever:
		until = time.Now().Add(focusLasts)
	case at > time.Now().Unix():
		until = time.Unix(at, 0)
	case !was:
		return true // it is off: a pause there may be isn't its
	}
	on := !until.IsZero()
	if under.After(until) {
		until = under
	}
	// turned on, it is asked for even if it seems to be so: what was read may be old
	if s != nil && (on || !until.Equal(has)) && s.Snooze(until) != nil {
		return false
	}
	if !on {
		under = time.Time{}
	}
	w.fs.SetPrefs(map[string]any{focusAsked: int(until.Unix()), focusAlong: false})
	w.goesUnder(under)
	w.paused(until)
	return true
}

// goesUnder notes that a pause that isn't focus mode's goes on until then; zero: there is none.
func (w *World) goesUnder(until time.Time) {
	at := 0
	if !until.IsZero() {
		at = int(until.Unix())
	}
	if at > 0 || w.endsAt(focusUnder) > 0 {
		w.fs.SetPrefs(map[string]any{focusUnder: at})
	}
}

// toldOfPause is the service pausing until then. With focus mode on, a pause it didn't ask for
// is somebody's, who asked for it here or on another device.
func (w *World) toldOfPause(until time.Time) {
	if w.focusEnds() == 0 {
		return
	}
	if off := until.Unix() - w.endsAt(focusAsked); off < -120 || off > 120 { // a service may round it
		w.goesUnder(until)
	}
}

// pausedByHand is a pause the viewer asked for, which stays when focus mode ends.
func (w *World) pausedByHand(until time.Time) {
	if !until.IsZero() && w.focusEnds() > 0 {
		w.goesUnder(until)
	}
	w.paused(until)
}

// FocusCalendar is the preference that has focus mode come with the calendar's focus time.
const FocusCalendar = "tack_focus_calendar"

// FollowsFocus is whether focus mode is to come with the calendar's focus time, and the viewer
// didn't turn it on themselves. One that came with it before the app started pauses again.
func (w *World) FollowsFocus() bool {
	on, _ := w.fs.Prefs()[FocusCalendar].(bool)
	return on && (w.focusEnds() == 0 || w.FocusIsAlong())
}

// FocusAlong turns focus mode on until a time (zero: until FocusOver) with the service's own
// focus time, which has paused everything there.
func (w *World) FocusAlong(until time.Time) {
	at, pause := int64(focusForever), focusPause(focusForever)
	if !until.IsZero() {
		at, pause = until.Unix(), until
	}
	if !w.FocusIsAlong() { // else what it pauses is its own, from before the app started again
		w.mu.Lock()
		has := w.snooze
		w.mu.Unlock()
		if time.Until(has) <= 0 {
			has = time.Time{}
		}
		w.goesUnder(has)
	}
	if under := time.Unix(w.endsAt(focusUnder), 0); under.After(pause) {
		pause = under
	}
	w.fs.SetPrefs(map[string]any{focusPref: int(at), focusAsked: 0, focusAlong: true})
	w.fs.Push(map[string]any{"type": "pref_change", "name": focusPref, "value": at})
	w.paused(pause)
}

// NoOtherPause is the service pausing only for its own focus time: a pause that was to go on
// after it was ended on another device, perhaps while the app was closed.
func (w *World) NoOtherPause() {
	if w.FocusIsAlong() && w.endsAt(focusUnder) > 0 {
		w.goesUnder(time.Time{})
		w.paused(focusPause(w.focusEnds()))
	}
}

// focusPause is until when a focus mode that ends at at pauses.
func focusPause(at int64) time.Time {
	if at == focusForever {
		return time.Now().Add(focusLasts)
	}
	return time.Unix(at, 0)
}

// FocusOver turns focus mode off, and with it what it paused. left is until when the service
// goes on pausing, for a reason of its own; zero: it doesn't.
func (w *World) FocusOver(left time.Time) {
	if w.focusEnds() == 0 {
		return
	}
	w.fs.SetPrefs(map[string]any{focusPref: 0, focusUnder: 0, focusAsked: 0, focusAlong: false})
	w.fs.Push(map[string]any{"type": "pref_change", "name": focusPref, "value": 0})
	w.mu.Lock()
	paused := time.Until(w.snooze) > 0
	w.snooze = left
	w.mu.Unlock()
	if paused {
		w.fs.Push(map[string]any{"type": "dnd_updated", "user": SelfID, "dnd_status": w.snoozeStatus()})
	}
}
