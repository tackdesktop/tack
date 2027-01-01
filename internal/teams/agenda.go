package teams

import (
	"cmp"
	"context"
	"errors"
	"html"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/agenda"
	"github.com/some-du6e/clack/internal/demo"
)

// The calendar's own page: any days, each stretch of them read once and kept
// while it is looked at.

const (
	spanFresh = 2 * time.Minute
	spanRetry = 20 * time.Second
	spanShut  = 10 * time.Minute // the account may not read it
	spansKept = 12
)

type calSpanKey struct{ from, to int64 }

type calSpanRead struct {
	from, to time.Time
	events   []calEvent
	known    bool
	err      error
	at, used time.Time // read, and last looked at
	busy     bool
}

var errCalendarClosed = errors.New("calendar not allowed")

// Agenda is the calendar as its page reads it.
func (b *Bridge) Agenda() agenda.Source { return calendarPage{b} }

type calendarPage struct{ b *Bridge }

func (p calendarPage) Writes() bool { return p.b.remote != nil && p.b.remote.write }

func (p calendarPage) OnChange(f func(note string)) {
	p.b.cal.mu.Lock()
	p.b.cal.changed = f
	p.b.cal.mu.Unlock()
}

func (p calendarPage) Between(from, to time.Time) ([]agenda.Event, bool, error) {
	c, now := &p.b.cal, time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	k := calSpanKey{from.Unix(), to.Unix()}
	s := c.spans[k]
	if s == nil {
		if c.spans == nil {
			c.spans = map[calSpanKey]*calSpanRead{}
		}
		if len(c.spans) >= spansKept {
			c.dropSpan()
		}
		s = &calSpanRead{from: from, to: to}
		c.spans[k] = s
	}
	s.used = now
	wait := spanFresh
	switch {
	case errors.Is(s.err, errCalendarClosed):
		wait = spanShut
	case s.err != nil:
		wait = spanRetry
	}
	if !s.busy && now.Sub(s.at) > wait && p.b.remote != nil {
		s.busy = true
		go p.b.readSpan(s)
	}
	out := make([]agenda.Event, 0, len(s.events))
	for _, e := range s.events {
		out = append(out, e.shown(now.Location()))
	}
	return out, s.known, s.err
}

// dropSpan forgets what was looked at the longest ago. Under mu.
func (c *calendar) dropSpan() {
	var old calSpanKey
	var at time.Time
	for k, s := range c.spans {
		if !s.busy && (at.IsZero() || s.used.Before(at)) {
			old, at = k, s.used
		}
	}
	delete(c.spans, old)
}

func (b *Bridge) readSpan(s *calSpanRead) {
	c := &b.cal
	c.mu.Lock()
	turn := c.turn
	c.mu.Unlock()
	ctx, cancel := context.WithTimeout(b.ctx, 40*time.Second)
	defer cancel()
	events, err := b.remote.calendar(ctx, s.from, s.to, 500)
	if isStatus(err, 401) || isStatus(err, 403) {
		err = errors.Join(errCalendarClosed, err)
	}
	_ = logged(err)
	now := time.Now()
	c.mu.Lock()
	s.busy, s.at = false, now
	was, had, late := s.err != nil, s.known, turn != c.turn
	if late { // asked before the viewer changed something
		s.at = time.Time{}
	}
	if s.err = err; err == nil && !(late && had) {
		events = c.done.over(now, settled(events, now.Location()), s.from, s.to)
		same := had && !was && slices.EqualFunc(s.events, events, sameEvent)
		s.events, s.known = events, true
		if same && !late {
			c.mu.Unlock()
			return
		}
	}
	changed := c.changed
	c.mu.Unlock()
	if changed != nil {
		changed("")
	}
}

// respan shows d in the days kept and has them read again. Under mu.
func (c *calendar) respan(now time.Time) {
	c.turn++
	for _, s := range c.spans {
		s.at = time.Time{}
		if s.known {
			s.events = c.done.over(now, s.events, s.from, s.to)
		}
	}
}

// find is the event with id, wherever it was read. Under mu.
func (c *calendar) find(id string) (calEvent, bool) {
	if e := ofID(c.events, id); len(e) > 0 {
		return e[0], true
	}
	for _, s := range c.spans {
		if e := ofID(s.events, id); len(e) > 0 {
			return e[0], true
		}
	}
	return calEvent{}, false
}

// answered notes the viewer's answer everywhere the event is. Under mu.
func (c *calendar) answered(id, response string) {
	put := func(es []calEvent) []calEvent {
		es = slices.Clone(es)
		if e := ofID(es, id); len(e) > 0 {
			e[0].Response.Response = response
		}
		return es
	}
	c.events = put(c.events)
	for _, s := range c.spans {
		s.events = put(s.events)
	}
}

// tell says that the calendar changed, and what the viewer did.
func (b *Bridge) tell(note string) {
	b.cal.mu.Lock()
	f := b.cal.changed
	b.cal.mu.Unlock()
	if f != nil {
		f(note)
	}
}

// unmarked is a message's text without its marks.
func unmarked(s string) string {
	return strings.TrimSpace(html.UnescapeString(strings.NewReplacer(":white_check_mark:", "", "*", "").Replace(s)))
}

func (e calEvent) shown(loc *time.Location) agenda.Event {
	out := agenda.Event{ID: e.ID, Title: strings.TrimSpace(e.Subject), Start: e.Start.at().In(loc), End: e.End.at().In(loc), AllDay: e.AllDay, Cancelled: e.Cancelled, Mine: e.Mine,
		Answer: rsvps[strings.ToLower(e.Response.Response)], Invited: len(people(e.Guests)), Join: e.join(), Place: e.Location.Name, Text: e.starts()}
	if out.Mine {
		out.Answer = "accepted"
	}
	if safeURL(e.Link) {
		out.Link = e.Link
	}
	if out.Place == out.Join { // the address isn't a place
		out.Place = ""
	}
	return out
}

// join is where the call is: Teams', or an address given as the place.
func (e calEvent) join() string {
	if e.Meeting.Join != "" {
		return e.Meeting.Join
	}
	if u, err := url.Parse(e.Location.Name); err == nil && u.Scheme == "https" && u.Host != "" {
		return e.Location.Name
	}
	return ""
}

// starts is how the description starts, without the invitation Teams adds.
func (e calEvent) starts() string {
	s, _, _ := strings.Cut(e.Preview, "________")
	return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
}

func (p calendarPage) Details(id string) (agenda.Details, bool) {
	b := p.b
	b.cal.mu.Lock()
	e, ok := b.cal.find(id)
	b.cal.mu.Unlock()
	if !ok || b.remote == nil {
		return agenda.Details{}, false
	}
	ctx, cancel := context.WithTimeout(b.ctx, 20*time.Second)
	defer cancel()
	b.meetGuests(ctx, []calEvent{e})
	organizer, guests := b.attending(e)
	out := agenda.Details{Organizer: organizer}
	for _, g := range guests {
		out.Guests = append(out.Guests, agenda.Guest{User: g.user, Answer: strings.TrimPrefix(g.answer, "needs_action")})
	}
	return out, true
}

type attendee struct{ user, answer string }

// attending is who made e and who is invited, the viewer too, with their
// answers as an event's card has them.
func (b *Bridge) attending(e calEvent) (organizer string, out []attendee) {
	mine := false
	own := rsvps[strings.ToLower(e.Response.Response)]
	for _, g := range e.Guests {
		if strings.EqualFold(g.Type, "resource") { // a room
			continue
		}
		a := attendee{answer: cmp.Or(rsvps[strings.ToLower(g.Status.Response)], "needs_action")}
		if !mine && b.isSelf(g.calPerson) {
			// the list lags behind the viewer's own answer
			mine, a = true, attendee{demo.SelfID, cmp.Or(own, a.answer)}
		} else {
			a.user = b.guest(g.calPerson)
		}
		out = append(out, a)
	}
	if !mine && !e.Mine && len(out) > 0 { // invited through a group
		out = append(out, attendee{demo.SelfID, cmp.Or(own, "needs_action")})
	}
	if e.Mine {
		return demo.SelfID, out
	}
	return b.guest(e.Organizer), out
}

func (p calendarPage) New(token string, at time.Time, length time.Duration) {
	p.b.newMeeting(token, at, int(length/time.Minute))
}
func (p calendarPage) Huddle(token, title string, guests []string) {
	p.b.plan(token, nextHalfHour(time.Now()), 30, planned{huddle: true, title: title, guests: guests})
}
func (p calendarPage) Move(token, id string, at time.Time, length time.Duration) {
	p.b.meetingForm(token, calMove, id, at, int(length/time.Minute))
}
func (p calendarPage) Cancel(token, id string)        { p.b.meetingForm(token, calDrop, id, time.Time{}, 0) }
func (p calendarPage) Answer(id, answer string) error { return p.b.Answer(id, answer) }
