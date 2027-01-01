package teams

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/demo"
)

// Times when everybody of a meeting is free, asked for from its form. The
// calendars tell only when each person is busy; nothing is written.

const (
	calFree   = "tack_cal_free" // the button that looks for them
	calPick   = "tack_cal_pick" // one of them; its value is the start, in Unix seconds
	schedules = graph + "/me/calendar/getSchedule"
	freeDays  = 14
	freeMost  = 6  // times shown
	freeADay  = 2  // of one day
	askMost   = 20 // calendars Graph gives at once
)

type busySpan struct{ from, to time.Time }

// whenBusy is what one person's calendar shows the others.
type whenBusy struct {
	ID    string `json:"scheduleId"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
	Items []struct {
		Status string  `json:"status"`
		Start  calTime `json:"start"`
		End    calTime `json:"end"`
	} `json:"scheduleItems"`
	Hours struct {
		Days  []string `json:"daysOfWeek"`
		Start string   `json:"startTime"`
		End   string   `json:"endTime"`
		Zone  struct {
			Name string `json:"name"`
		} `json:"timeZone"`
	} `json:"workingHours"`
}

// calendarsOf asks for up to askMost of them.
func (b *Bridge) calendarsOf(ctx context.Context, mails []string, from, to time.Time) ([]whenBusy, error) {
	stamp := func(t time.Time) obj { return obj{"dateTime": t.UTC().Format(calWall), "timeZone": "UTC"} }
	var out struct {
		Value []whenBusy `json:"value"`
	}
	err := b.remote.do(ctx, "agendas", http.MethodPost, audGraph, schedules, obj{"schedules": mails, "startTime": stamp(from), "endTime": stamp(to), "availabilityViewInterval": 30}, &out)
	return out.Value, err
}

// scheduleOf reads when the people at mails are busy, the viewer's first, and
// the viewer's working day. unseen are those whose calendar Graph doesn't show.
func (b *Bridge) scheduleOf(ctx context.Context, mails []string, from, to time.Time) (busy []busySpan, unseen []string, day workDay, err error) {
	day = workDay{from: 9 * time.Hour, to: 18 * time.Hour}
	if mails[0] == "" {
		mails, unseen = mails[1:], []string{tr("você")}
	}
	known, own := len(unseen) == 0, ""
	if known {
		own = mails[0]
	}
	for part := range slices.Chunk(mails, askMost) {
		all, err := b.calendarsOf(ctx, part, from, to)
		if err != nil {
			return nil, nil, day, err
		}
		seen := map[string]bool{}
		for _, s := range all {
			if s.Error != nil {
				continue
			}
			seen[strings.ToLower(s.ID)] = true
			if known && strings.EqualFold(s.ID, own) { // the viewer's own, in the time of this computer
				day.set(s.Hours.Days, s.Hours.Start, s.Hours.End)
			}
			for _, it := range s.Items {
				if st := strings.ToLower(it.Status); st != "free" && st != "workingelsewhere" {
					busy = append(busy, busySpan{it.Start.at(), it.End.at()})
				}
			}
		}
		for _, m := range part {
			if !seen[strings.ToLower(m)] {
				unseen = append(unseen, m)
			}
		}
	}
	return busy, unseen, day, nil
}

// workDay is when the viewer works.
type workDay struct {
	days     []time.Weekday // none: Monday to Friday
	from, to time.Duration
}

func (d *workDay) set(days []string, from, to string) {
	clock := func(s string) (time.Duration, bool) {
		s, _, _ = strings.Cut(s, ".")
		t, err := time.Parse("15:04:05", s)
		return time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute, err == nil
	}
	f, ok1 := clock(from)
	t, ok2 := clock(to)
	if ok1 && ok2 && t > f {
		d.from, d.to = f, t
	}
	for w := time.Sunday; w <= time.Saturday; w++ {
		if slices.ContainsFunc(days, func(s string) bool { return strings.EqualFold(s, w.String()) }) {
			d.days = append(d.days, w)
		}
	}
}

func (d workDay) works(w time.Weekday) bool {
	if len(d.days) == 0 {
		return w != time.Sunday && w != time.Saturday
	}
	return slices.Contains(d.days, w)
}

// freeTimes are the first starts, on the hour or the half hour, with length
// free of busy, within the working day.
func freeTimes(from time.Time, length time.Duration, busy []busySpan, day workDay) (out []time.Time) {
	for i := range freeDays {
		start := dayStart(from).AddDate(0, 0, i)
		if !day.works(start.Weekday()) {
			continue
		}
		wall := func(d time.Duration) time.Time { // a clock's time, also on the days clocks change
			return time.Date(start.Year(), start.Month(), start.Day(), 0, int(d/time.Minute), 0, 0, start.Location())
		}
		got := 0
		for d := (day.from + 29*time.Minute).Truncate(30 * time.Minute); d+length <= day.to && got < freeADay; d += 30 * time.Minute {
			at := wall(d)
			if at.Before(from) || slices.ContainsFunc(busy, func(b busySpan) bool { return b.from.Before(at.Add(length)) && at.Before(b.to) }) {
				continue
			}
			if out = append(out, at); len(out) == freeMost {
				return out
			}
			got++
			d += max(length, 4*time.Hour) // the other one in another part of the day
			d = (d - time.Nanosecond).Truncate(30 * time.Minute)
		}
	}
	return out
}

func freeButton() obj {
	return obj{"type": "actions", "block_id": "free", "elements": []any{obj{"type": "button", "action_id": calFree, "value": calFree, "text": pt(tr("Ver horários livres"), 60)}}}
}

func note(text string) obj {
	return obj{"type": "context", "block_id": "freenote", "elements": []any{obj{"type": "mrkdwn", "text": text}}}
}

// freeBlocks are the times found, as buttons.
func (b *Bridge) freeBlocks(times []time.Time, length time.Duration, unseen []string) []any {
	out := []any{}
	if len(times) == 0 {
		out = append(out, note(tr("Não achei ")+span(length)+tr(" livres para todos nos próximos dias. Tente menos tempo ou outro dia.")))
	} else {
		var buttons []any
		for _, t := range times {
			buttons = append(buttons, obj{"type": "button", "action_id": calPick + "_" + strconv.Itoa(len(buttons)), "value": strconv.FormatInt(t.Unix(), 10), "text": pt(tr(weekdays[t.Weekday()])[:3]+" "+t.Format(tr("02/01 15:04")), 60)})
		}
		out = append(out, note(tr("*Livres para todos* por ")+span(length)+tr(". Escolha um:")), obj{"type": "actions", "block_id": "freetimes", "elements": buttons})
	}
	if len(unseen) > 0 {
		out = append(out, obj{"type": "context", "block_id": "unseen", "elements": []any{obj{"type": "mrkdwn", "text": tr(":warning: Sem a agenda de ") + escape(strings.Join(unseen, ", ")) + tr(". Confirme com quem falta.")}}})
	}
	return out
}

func span(d time.Duration) string {
	if d < time.Hour || d%time.Hour != 0 {
		return strconv.Itoa(int(d/time.Minute)) + " min"
	}
	return strconv.Itoa(int(d/time.Hour)) + " h"
}

// timeForm is a form that can look for a time: meetingForm's two.
type timeForm struct {
	title, send string
	blocks      func(turn int, at time.Time) []any // turn is new each time at is set
	with        func(ctx context.Context, s formState) (mails []string, skip *calEvent, wrong string)
	length      func(formState) time.Duration

	turn  int
	at    time.Time
	found []any
	asked int // the latest search
}

// turned names a block whose value a click sets: the client keeps what is
// under a name it has.
func turned(id string, turn int) string {
	if turn == 0 {
		return id
	}
	return id + "~" + strconv.Itoa(turn)
}

// inForm answers a click in an open form.
func (b *Bridge) inForm(view, action, value string, state json.RawMessage) {
	b.media1.Lock()
	f, ok := b.forms[view]
	b.media1.Unlock()
	if !ok || f.time == nil {
		return
	}
	draw := func(change func(*timeForm) bool) {
		b.media1.Lock()
		if _, open := b.forms[view]; !open || !change(f.time) {
			b.media1.Unlock()
			return
		}
		blocks := slices.Clone(f.time.blocks(f.time.turn, f.time.at))
		b.media1.Unlock()
		if i := slices.IndexFunc(blocks, func(x any) bool { return x.(obj)["block_id"] == "free" }); i >= 0 {
			blocks = slices.Insert(blocks, i+1, f.time.found...)
		}
		b.sess.World.UpdateView(b.view(view, f.time.title, f.time.send, blocks, f))
	}
	switch {
	case action == calFree:
		var s formState
		s.read(state)
		mine := 0
		draw(func(t *timeForm) bool {
			t.asked++
			mine, t.found = t.asked, []any{note(":hourglass_flowing_sand: Vendo as agendas…")}
			return true
		})
		found := b.lookForTime(f.time, s)
		draw(func(t *timeForm) bool { t.found = found; return mine == t.asked })
	case strings.HasPrefix(action, calPick):
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return
		}
		draw(func(t *timeForm) bool {
			t.at = time.Unix(n, 0)
			t.turn++
			t.asked++
			t.found = []any{note(":white_check_mark: " + tr(weekdays[t.at.Weekday()]) + ", " + t.at.Format(tr("02/01 às 15:04")) + ".")}
			return true
		})
	}
}

func (b *Bridge) lookForTime(f *timeForm, s formState) []any {
	ctx, cancel := b.writing()
	defer cancel()
	mails, skip, wrong := f.with(ctx, s)
	if wrong != "" {
		return []any{note(wrong)}
	}
	from := nextHalfHour(time.Now())
	if d, err := time.ParseInLocation("2006-01-02", s["day"]["v"].Date, time.Local); err == nil && d.After(from) {
		from = d
	}
	busy, unseen, day, err := b.scheduleOf(ctx, mails, from, dayStart(from).AddDate(0, 0, freeDays))
	if logged(err) != nil {
		return []any{note(tr("O Teams não mostrou as agendas. Tente de novo."))}
	}
	if skip != nil { // the meeting itself doesn't stand in its own way
		busy = slices.DeleteFunc(busy, func(b busySpan) bool { return b.from.Equal(skip.Start.at()) && b.to.Equal(skip.End.at()) })
	}
	length := cmp.Or(f.length(s), 30*time.Minute)
	return b.freeBlocks(freeTimes(from, length, busy, day), length, unseen)
}

// ownMail is the viewer's address.
func (b *Bridge) ownMail(ctx context.Context) string {
	u, _ := b.person(demo.SelfID)
	if u.Email == "" {
		if got, err := b.remote.someProfiles(ctx, []string{b.tenant.Self}); err == nil {
			u.Email = got[b.tenant.Self].Email
		}
	}
	return cmp.Or(u.Email, b.remote.me.Email)
}
