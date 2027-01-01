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
		return okMap("statuses", append([]plannedStatus{}, w.planned...)), true
	case "users.customStatus.schedule":
		num := func(k string) int64 { n, _ := strconv.ParseInt(f.Get(k), 10, 64); return n }
		p := plannedStatus{ID: f.Get("custom_status_id"), Emoji: f.Get("emoji"), Text: f.Get("text"), Canonical: f.Get("text_canonical"),
			Duration: "custom", Start: num("date_scheduled"), End: num("date_expire"), Dnd: f.Get("is_dnd") == "true"}
		if p.Text == "" && p.Emoji == "" || p.Start <= 0 || p.End != 0 && (p.End <= p.Start || p.End <= time.Now().Unix()) {
			return failMap("invalid_arguments"), true
		}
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

// StartStatus sets the planned status whose time came. Of several, as after a
// night asleep, it is the last to have started, and one that would have ended
// already is forgotten. One the service refused is tried again at the next call.
func (w *World) StartStatus(now time.Time) {
	s := w.settings()
	if s == nil {
		return
	}
	var due []plannedStatus
	w.mu.Lock()
	for _, p := range w.planned {
		if p.Start <= now.Unix() {
			due = append(due, p)
		}
	}
	w.mu.Unlock()
	if len(due) == 0 {
		return
	}
	if p := due[len(due)-1]; p.End == 0 || p.End > now.Unix() {
		var until time.Time
		if p.End != 0 {
			until = time.Unix(p.End, 0)
		}
		if s.Status(p.Text, p.Emoji, until) != nil {
			return
		}
		raw, _ := json.Marshal(map[string]any{"status_text": p.Text, "status_emoji": p.Emoji, "status_expiration": p.End})
		w.setSelfProfile(url.Values{"profile": {string(raw)}})
		if p.Dnd {
			if until.IsZero() {
				until = now.Add(6 * 7 * 24 * time.Hour) // what Slack pauses for with no end
			}
			if s.Snooze(until) == nil {
				w.paused(until)
			}
		}
		log.Print("teams: status agendado definido")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.planned = slices.DeleteFunc(w.planned, func(o plannedStatus) bool { return slices.Contains(due, o) })
}

// paused keeps until when notifications are paused, and tells the client.
func (w *World) paused(until time.Time) {
	w.mu.Lock()
	w.snooze = until
	w.mu.Unlock()
	w.fs.Push(map[string]any{"type": "dnd_updated", "user": SelfID, "dnd_status": w.snoozeStatus()})
}
