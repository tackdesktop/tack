package teams

import (
	"slices"
	"time"

	"github.com/some-du6e/clack/internal/agenda"
	"github.com/some-du6e/clack/internal/demo"
)

// MadeUpAgenda is a calendar of the made-up company, around now.
func (b *Bridge) MadeUpAgenda(now time.Time) agenda.Source {
	a := &madeUpAgenda{guests: map[string][]agenda.Guest{}}
	b.umu.RLock()
	var all []string
	for id := range b.users {
		if id != demo.SelfID {
			all = append(all, id)
		}
	}
	b.umu.RUnlock()
	slices.Sort(all)
	who := func(i int) string { return all[(i%len(all)+len(all))%len(all)] }
	monday := agenda.Day(now).AddDate(0, 0, -(int(now.Weekday())+6)%7)
	add := func(day int, from, to float64, title, answer string, mine bool, guests int) *agenda.Event {
		at := func(h float64) time.Time { return monday.AddDate(0, 0, day).Add(time.Duration(h * float64(time.Hour))) }
		e := agenda.Event{ID: slackID("ev", title+at(from).String()), Title: title, Start: at(from), End: at(to), Mine: mine, Answer: answer, Join: "https://teams.example/" + title}
		gs := []agenda.Guest{{User: demo.SelfID, Answer: answer}}
		for i := range min(guests, len(all)) {
			gs = append(gs, agenda.Guest{User: who(i + day), Answer: []string{"accepted", "accepted", "", "tentative", "declined"}[i%5]})
		}
		a.organizer = append(a.organizer, who(day))
		a.guests[e.ID], e.Invited = gs, len(gs)
		a.events = append(a.events, e)
		return &a.events[len(a.events)-1]
	}
	for w := -1; w <= 3; w++ {
		for d := range 5 {
			add(7*w+d, 9.5, 9.75, tr("Daily do time"), "accepted", false, 5)
		}
		add(7*w, 14, 15, tr("Planejamento da semana"), "accepted", true, 6)
		add(7*w+1, 10, 11.5, tr("Revisão do desenho"), "", false, 4)
		add(7*w+1, 11, 12, tr("Entrevista"), "tentative", false, 2)
		add(7*w+2, 10, 11, tr("Conversa individual"), "accepted", true, 1).Text = tr("Pauta livre")
		add(7*w+2, 15, 16.5, tr("Demonstração para o cliente"), "accepted", false, 5).Place = tr("Sala 3")
		add(7*w+3, 13, 14, tr("Arquitetura do catálogo"), "accepted", false, 4)
		add(7*w+3, 13.5, 14.5, tr("Alinhamento de prazos"), "declined", false, 3)
		add(7*w+3, 14, 15, tr("Revisão do incidente"), "accepted", false, 6)
		add(7*w+4, 16, 17, tr("Retrospectiva"), "accepted", true, 5)
	}
	trip := add(1, 0, 48, tr("Encontro do time"), "accepted", false, 6)
	trip.AllDay, trip.Join = true, ""
	return a
}

type madeUpAgenda struct {
	events    []agenda.Event
	organizer []string
	guests    map[string][]agenda.Guest
}

func (a *madeUpAgenda) Between(from, to time.Time) (out []agenda.Event, known bool, err error) {
	for _, e := range a.events {
		if e.Start.Before(to) && e.End.After(from) {
			out = append(out, e)
		}
	}
	return out, true, nil
}

func (a *madeUpAgenda) Details(id string) (agenda.Details, bool) {
	i := slices.IndexFunc(a.events, func(e agenda.Event) bool { return e.ID == id })
	if i < 0 {
		return agenda.Details{}, false
	}
	return agenda.Details{Organizer: a.organizer[i], Guests: a.guests[id]}, true
}

func (*madeUpAgenda) OnChange(func(string))                         {}
func (*madeUpAgenda) Writes() bool                                  { return false }
func (*madeUpAgenda) New(string, time.Time, time.Duration)          {}
func (*madeUpAgenda) Huddle(string, string, []string)               {}
func (*madeUpAgenda) Move(string, string, time.Time, time.Duration) {}
func (*madeUpAgenda) Cancel(string, string)                         {}
func (*madeUpAgenda) Answer(string, string) error                   { return errNotHere }
