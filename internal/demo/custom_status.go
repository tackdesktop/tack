package demo

import (
	"encoding/json"
	"log"
	"net/url"
	"slices"
	"strconv"
	"time"
)

// plannedStatus is a status to be set at a time. The service has nothing of the
// kind: this process keeps it and sets it, which takes it to be running then.
type plannedStatus struct {
	ID        string `json:"id"`
	Emoji     string `json:"emoji"`
	Text      string `json:"text"`
	Canonical string `json:"text_canonical"`
	Duration  string `json:"duration"`
	Start     int64  `json:"date_scheduled"`
	End       int64  `json:"date_expire"` // 0: it stays
	Dnd       bool   `json:"is_dnd"`
	// Set is one the service has, whose pause it didn't take yet.
	Set bool `json:"set,omitempty"`
}

// maxPlanned is how many Slack allows.
const maxPlanned = 5

func byStart(a, b plannedStatus) int { return int(a.Start - b.Start) }

// statusAPI answers the methods about the statuses planned.
func (w *World) statusAPI(method string, f url.Values) (out any, handled bool) {
	switch method {
	case "users.customStatus.list":
		w.mu.Lock()
		defer w.mu.Unlock()
		out := []plannedStatus{}
		for _, p := range w.planned {
			if !p.Set {
				out = append(out, p)
			}
		}
		return okMap("statuses", out), true
	case "users.customStatus.schedule":
		num := func(k string) int64 { n, _ := strconv.ParseInt(f.Get(k), 10, 64); return n }
		p := plannedStatus{ID: f.Get("custom_status_id"), Emoji: f.Get("emoji"), Text: f.Get("text"), Canonical: f.Get("text_canonical"),
			Duration: "custom", Start: num("date_scheduled"), End: num("date_expire"), Dnd: f.Get("is_dnd") == "true"}
		if p.Text == "" && p.Emoji == "" || p.Start <= 0 || p.End != 0 && (p.End <= p.Start || p.End <= time.Now().Unix()) {
			return failMap("invalid_arguments"), true
		}
		defer w.toldPlanned() // once w.mu is free
		w.mu.Lock()
		defer w.mu.Unlock()
		if p.ID != "" {
			i := slices.IndexFunc(w.planned, func(o plannedStatus) bool { return o.ID == p.ID })
			if i < 0 { // its time came meanwhile
				return failMap("status_not_found"), true
			}
			w.planned[i] = p
		} else {
			if len(w.planned) >= maxPlanned {
				return failMap("too_many_scheduled_statuses"), true
			}
			p.ID = "Cs" + strconv.FormatInt(time.Now().UnixNano(), 36)
			w.planned = append(w.planned, p)
		}
		slices.SortStableFunc(w.planned, byStart)
		return okMap("scheduled_status", p), true
	case "users.customStatus.deleteScheduled":
		defer w.toldPlanned()
		w.mu.Lock()
		defer w.mu.Unlock()
		w.planned = slices.DeleteFunc(w.planned, func(o plannedStatus) bool { return o.ID == f.Get("custom_status_id") })
		return okMap(), true
	}
	return nil, false
}

// NextStatus is when the next planned status starts, the zero time with none.
func (w *World) NextStatus() time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.planned) == 0 {
		return time.Time{}
	}
	return time.Unix(w.planned[0].Start, 0)
}

// toldPlanned follows a change of the list: what was refused before says nothing
// of it.
func (w *World) toldPlanned() {
	w.mu.Lock()
	w.planTries, w.planRest, w.planTold = 0, time.Time{}, false
	w.mu.Unlock()
	if w.custom != nil && w.custom.Planned != nil {
		w.custom.Planned()
	}
}

// StatusElsewhere is a Settings that knows of a status set in another of the
// service's apps.
type StatusElsewhere interface {
	// StatusSince reports whether the viewer set one after t, other than this.
	StatusSince(t time.Time, text, emoji string) (bool, error)
}

// StartStatus sets the planned status whose time came, and reports whether the
// list changed. Of several, as after a night asleep, it is the last to have
// started that isn't over. One the service refused waits longer each time, and
// refused is its text when that is to be told.
func (w *World) StartStatus(now time.Time) (changed bool, refused string) {
	s := w.settings()
	if s == nil {
		return false, ""
	}
	w.mu.Lock()
	var due []plannedStatus
	for _, p := range w.planned {
		if p.Start <= now.Unix() {
			due = append(due, p)
		}
	}
	rests, snoozed := now.Before(w.planRest), w.snooze
	w.mu.Unlock()
	if len(due) == 0 || rests {
		return false, ""
	}
	forget := func() {
		w.mu.Lock()
		w.planned = slices.DeleteFunc(w.planned, func(o plannedStatus) bool { return slices.Contains(due, o) })
		w.planTries, w.planRest, w.planTold = 0, time.Time{}, false
		w.mu.Unlock()
	}
	wait := func() (tries int) {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.planTries++
		w.planRest = now.Add(min(15*time.Second<<min(w.planTries-1, 6), 15*time.Minute))
		return w.planTries
	}
	at := -1
	for i, p := range due {
		if p.End == 0 || p.End > now.Unix() {
			at = i
		}
	}
	if at < 0 {
		forget()
		return true, ""
	}
	p := due[at]
	until := time.Time{}
	if p.End != 0 {
		until = time.Unix(p.End, 0)
	}
	if !p.Set {
		if e, ok := s.(StatusElsewhere); ok && now.Unix()-p.Start > 120 {
			later, err := e.StatusSince(time.Unix(p.Start, 0), p.Text, p.Emoji)
			if err != nil && wait() <= 3 { // after that it is set without knowing
				return false, ""
			}
			if err == nil && later { // what they chose after it stays
				forget()
				return true, ""
			}
		}
		if set, err := w.startPlanned(s, p, until); err != nil {
			tries := wait()
			w.mu.Lock()
			defer w.mu.Unlock()
			if tries < 3 || w.planTold {
				return false, ""
			}
			w.planTold = true
			return false, p.Text
		} else if !set {
			return false, ""
		}
		log.Print("teams: status agendado definido")
	}
	if until.IsZero() {
		until = now.Add(6 * 7 * 24 * time.Hour) // what Slack pauses for with no end
	}
	// the calendar's focus time pauses in the service by itself, and may end before the status
	along := w.FocusIsAlong() && until.Unix() > w.endsAt(focusUnder)
	if p.Dnd && (along || until.After(snoozed)) {
		if s.Snooze(until) != nil {
			w.mu.Lock()
			if i := slices.Index(w.planned, p); i >= 0 {
				w.planned[i].Set = true
			}
			w.mu.Unlock()
			wait()
			return true, ""
		}
		w.pausedByHand(until)
	} else if p.Dnd && w.focusEnds() > 0 && until.Unix() > w.endsAt(focusUnder) { // focus mode may end before it
		w.goesUnder(until)
	}
	forget()
	return true, ""
}

// startPlanned sets p, unless it was deleted or changed meanwhile: then what the
// viewer had is put back.
func (w *World) startPlanned(s Settings, p plannedStatus, until time.Time) (set bool, err error) {
	w.noting.Lock()
	defer w.noting.Unlock()
	listed := func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		return slices.Contains(w.planned, p)
	}
	if !listed() {
		return false, nil
	}
	if err := s.Status(p.Text, p.Emoji, until); err != nil {
		return false, err
	}
	if !listed() {
		text, emoji, until := w.ownStatus()
		_ = s.Status(text, emoji, until)
		return false, nil
	}
	raw, _ := json.Marshal(map[string]any{"status_text": p.Text, "status_emoji": p.Emoji, "status_expiration": p.End})
	w.setSelfProfile(url.Values{"profile": {string(raw)}})
	return true, nil
}

// ownStatus is the viewer's, as it is shown; nothing when it is over.
func (w *World) ownStatus() (text, emoji string, until time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	u := w.users[SelfID]
	if u == nil {
		return "", "", time.Time{}
	}
	p := u.Profile
	if p.StatusExpiration != 0 {
		if until = time.Unix(p.StatusExpiration, 0); time.Until(until) <= 0 {
			return "", "", time.Time{}
		}
	}
	return p.StatusText, p.StatusEmoji, until
}

// statusByHand sets the one the viewer chose, which the planned ones whose time
// had come when they did give way to.
func (w *World) statusByHand(s Settings, f url.Values, text, emoji string, until time.Time) (any, error) {
	chosen := time.Now().Unix()
	w.noting.Lock()
	defer w.noting.Unlock()
	if err := s.Status(text, emoji, until); err != nil {
		return nil, err
	}
	out := w.setSelfProfile(f)
	w.mu.Lock()
	n := len(w.planned)
	w.planned = slices.DeleteFunc(w.planned, func(p plannedStatus) bool { return p.Start <= chosen })
	gone := len(w.planned) != n
	w.mu.Unlock()
	if gone {
		w.toldPlanned()
	}
	return out, nil
}

// paused keeps until when notifications are paused, and tells the client.
func (w *World) paused(until time.Time) {
	w.mu.Lock()
	w.snooze = until
	w.mu.Unlock()
	if time.Until(until) <= 0 {
		w.FocusOver(time.Time{})
	}
	w.fs.Push(map[string]any{"type": "dnd_updated", "user": SelfID, "dnd_status": w.snoozeStatus()})
}
