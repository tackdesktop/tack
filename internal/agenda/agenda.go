// Package agenda is a calendar as the window shows it, whoever keeps it.
package agenda

import (
	"cmp"
	"slices"
	"time"
)

// Guest is somebody invited: User is their id in the workspace.
type Guest struct{ User, Answer string }

// Event is a meeting. Answer is the viewer's: "accepted", "declined",
// "tentative", or "" while they haven't given one.
type Event struct {
	ID, Title         string
	Start, End        time.Time
	AllDay, Cancelled bool
	Mine              bool // the viewer made it, and may move and cancel it
	Answer            string
	Invited           int // guests, the viewer too
	Place, Join, Link string
	Text              string // how its description starts
}

// Details are what is asked of one event, when it is opened.
type Details struct {
	Organizer string
	Guests    []Guest
}

// Source is where the events are. All but Details and Answer return at once.
type Source interface {
	// Between is what is known of the days in [from, to), and reads them
	// again when that is old. known is false until the first answer; err is
	// why the last reading failed.
	Between(from, to time.Time) (events []Event, known bool, err error)
	// Details finds who the guests are. It may take a while.
	Details(id string) (Details, bool)
	// OnChange is told when Between has something else to say; note, when
	// there is one, is what the viewer just did, in words.
	OnChange(func(note string))
	// Writes is whether the viewer may change anything.
	Writes() bool
	// New, Move and Cancel open their form in the client that made token.
	New(token string, at time.Time, length time.Duration)
	// Huddle opens the form of a huddle for later, with guests (ids).
	Huddle(token, title string, guests []string)
	// Move's has the event at at for length already: the zero time leaves it
	// where it is, and no length as long as it is.
	Move(token, id string, at time.Time, length time.Duration)
	Cancel(token, id string)
	Answer(id, answer string) error
}

// Day is the midnight t's day starts at.
func Day(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

// Long is whether e goes above the hours: a whole day, or more than one.
func (e Event) Long() bool { return e.AllDay || e.End.Sub(e.Start) >= 24*time.Hour }

// On is whether e takes any of the day that starts at day.
func (e Event) On(day time.Time) bool {
	next := day.AddDate(0, 0, 1)
	return e.Start.Before(next) && (e.End.After(day) || !e.Start.Before(day))
}

// Box is where an event goes in its day: from and to in minutes of the
// clock, in column Col of Of.
type Box struct {
	Event
	From, To, Col, Span, Of int
}

// shortest is the least a box takes, in minutes: less wouldn't fit its title.
const shortest = 20

// Lay places the events of a day side by side where they overlap, each as wide
// as what is free to its right.
func Lay(day time.Time, events []Event) []Box {
	var out []Box
	next := day.AddDate(0, 0, 1)
	for _, e := range events {
		if e.Long() || !e.On(day) {
			continue
		}
		b := Box{Event: e, To: 24 * 60}
		if s := e.Start.In(day.Location()); s.After(day) {
			b.From = s.Hour()*60 + s.Minute()
		}
		if t := e.End.In(day.Location()); t.Before(next) {
			b.To = t.Hour()*60 + t.Minute()
		}
		b.To = min(max(b.To, b.From+shortest), 24*60)
		b.From = min(b.From, b.To-shortest)
		out = append(out, b)
	}
	slices.SortStableFunc(out, func(x, y Box) int { return cmp.Or(cmp.Compare(x.From, y.From), cmp.Compare(y.To, x.To)) })
	for i := 0; i < len(out); {
		// a group: each overlaps one before it
		end, j := out[i].To, i+1
		for ; j < len(out) && out[j].From < end; j++ {
			end = max(end, out[j].To)
		}
		var cols []int // when each column is free
		for k := i; k < j; k++ {
			c := slices.IndexFunc(cols, func(free int) bool { return free <= out[k].From })
			if c < 0 {
				c = len(cols)
				cols = append(cols, 0)
			}
			cols[c], out[k].Col = out[k].To, c
		}
		for k := i; k < j; k++ {
			b := &out[k]
			b.Of, b.Span = len(cols), len(cols)-b.Col
			for _, o := range out[i:j] {
				if o.Col > b.Col && o.From < b.To && b.From < o.To {
					b.Span = min(b.Span, o.Col-b.Col)
				}
			}
		}
		i = j
	}
	return out
}

// Bar is an event over whole days: from day First to day Last of those shown,
// in line Line.
type Bar struct {
	Event
	First, Last, Line int
}

// Bars places the long events over the days shown.
func Bars(days []time.Time, events []Event) (out []Bar, lines int) {
	for _, e := range events {
		if !e.Long() {
			continue
		}
		b := Bar{Event: e, First: -1}
		for i, d := range days {
			if e.On(d) {
				if b.First < 0 {
					b.First = i
				}
				b.Last = i
			}
		}
		if b.First >= 0 {
			out = append(out, b)
		}
	}
	slices.SortStableFunc(out, func(x, y Bar) int {
		return cmp.Or(cmp.Compare(x.First, y.First), cmp.Compare(y.Last-y.First, x.Last-x.First))
	})
	var free []int
	for i := range out {
		b := &out[i]
		l := slices.IndexFunc(free, func(f int) bool { return f <= b.First })
		if l < 0 {
			l = len(free)
			free = append(free, 0)
		}
		free[l], b.Line = b.Last+1, l
	}
	return out, len(free)
}
