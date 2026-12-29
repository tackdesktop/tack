package teams

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/agenda"
	"github.com/some-du6e/clack/internal/demo"
)

func TestAgendaPage(t *testing.T) {
	b, p, _ := serveRemoteAs(t, true)
	src := b.Agenda()
	notes := make(chan string, 20)
	src.OnChange(func(n string) { notes <- n })
	from := agenda.Day(time.Now()).AddDate(0, 0, 30) // further than the conversation goes
	to := from.AddDate(0, 0, 7)
	at := from.Add(10 * time.Hour)
	f := func(t time.Time) string { return t.UTC().Format(calWall) }
	ev := func(id, more string, at time.Time) string {
		return fmt.Sprintf(`{"id":%q,"subject":%q,"start":{"dateTime":%q},"end":{"dateTime":%q}%s}`, id, id, f(at), f(at.Add(time.Hour)), more)
	}
	p.set("fetchShortProfile", `{"value":[{"mri":"8:orgid:ana","displayName":"Ana Modelo","email":"ana@contoso.example"}]}`)
	invited := `,"organizer":{"emailAddress":{"address":"ana@contoso.example","name":"Ana Modelo"}},"attendees":[{"type":"required","emailAddress":{"address":"ana@contoso.example"},"status":{"response":"accepted"}},{"type":"resource","emailAddress":{"address":"sala@contoso.example"}}],"location":{"displayName":"Sala 3"},"responseStatus":{"response":"notResponded"},"bodyPreview":"Trazer os números\r\n________________\r\nReunião do Microsoft Teams"`
	p.set("graph.microsoft.com/v1.0/me/calendarView?", `{"value":[`+ev("minha", `,"isOrganizer":true`, at)+","+ev("convite", invited, at.Add(-time.Hour))+
		`,{"id":"dia","subject":"dia","isAllDay":true,"start":{"dateTime":"`+from.Format("2006-01-02")+`T00:00:00"},"end":{"dateTime":"`+from.AddDate(0, 0, 1).Format("2006-01-02")+`T00:00:00"}}]}`)

	if es, known, err := src.Between(from, to); known || err != nil || len(es) != 0 {
		t.Fatalf("before the answer: %v %v %v", es, known, err)
	}
	wait := func(what string) string {
		t.Helper()
		select {
		case n := <-notes:
			return n
		case <-time.After(5 * time.Second):
			t.Fatal("nothing told: " + what)
			return ""
		}
	}
	wait("the first reading")
	es, known, err := src.Between(from, to)
	if !known || err != nil || len(es) != 3 || es[0].ID != "dia" || es[1].ID != "convite" || es[2].ID != "minha" {
		t.Fatalf("%+v %v %v", es, known, err)
	}
	if d := es[0]; !d.AllDay || !d.Start.Equal(from) || !d.End.Equal(from.AddDate(0, 0, 1)) {
		t.Errorf("the whole day: %v to %v", d.Start, d.End)
	}
	if c := es[1]; c.Answer != "" || c.Mine || c.Place != "Sala 3" || c.Text != "Trazer os números" || c.Invited != 1 || !c.Start.Equal(at.Add(-time.Hour)) {
		t.Errorf("the invitation: %+v", c)
	}
	if !es[2].Mine || es[2].Answer != "accepted" {
		t.Errorf("one's own: %+v", es[2])
	}
	asked := func(part string) (n int) {
		p.mu.Lock()
		defer p.mu.Unlock()
		for _, a := range p.asked {
			if strings.Contains(a, part) {
				n++
			}
		}
		return n
	}
	n := asked("calendarView")
	src.Between(from, to)
	if asked("calendarView") != n {
		t.Error("read again while fresh")
	}

	ana := b.userID("8:orgid:ana")
	d, ok := src.Details("convite")
	if !ok || d.Organizer != ana || len(d.Guests) != 2 || d.Guests[0] != (agenda.Guest{User: ana, Answer: "accepted"}) || d.Guests[1] != (agenda.Guest{User: demo.SelfID}) {
		t.Errorf("details %+v %v", d, ok)
	}
	if _, ok := src.Details("nenhum"); ok {
		t.Error("details of nothing")
	}

	// an answer to a meeting the conversation doesn't have
	if err := src.Answer("convite", "accepted"); err == nil {
		t.Error("answered though Graph refused")
	}
	p.set("POST graph.microsoft.com/v1.0/me/events/convite/accept", "null")
	if err := src.Answer("convite", "accepted"); err != nil {
		t.Fatal(err)
	}
	wait("the answer")
	if es, _, _ := src.Between(from, to); es[1].Answer != "accepted" {
		t.Errorf("the answer isn't shown: %+v", es[1])
	}

	// moving it: the form has it chosen, and the page shows it at once
	form := func(open func()) (string, string) {
		t.Helper()
		b.media1.Lock()
		clear(b.forms)
		b.media1.Unlock()
		open()
		b.media1.Lock()
		defer b.media1.Unlock()
		for id, f := range b.forms {
			return id, fmt.Sprint(f.time != nil)
		}
		t.Fatal("no form")
		return "", ""
	}
	form(func() { src.Move("web-1", "minha", time.Time{}, 0) })
	b.cal.mu.Lock()
	e, _ := b.cal.find("minha")
	b.cal.mu.Unlock()
	p.set("PATCH graph.microsoft.com/v1.0/me/events/minha", `{}`)
	late := at.Add(26 * time.Hour)
	var s formState
	s.read([]byte(fmt.Sprintf(`{"values":{"which":{"v":{"selected_option":{"value":"0"}}},"day":{"v":{"selected_date":%q}},"time":{"v":{"selected_time":%q}}}}`, late.Format("2006-01-02"), late.Format("15:04"))))
	if wrong := b.moveMeeting(s, []calEvent{e}); wrong != nil {
		t.Fatal(wrong)
	}
	for note := wait("the move"); !strings.Contains(note, "mudado"); note = wait("the move") {
		if strings.ContainsAny(note, "*:") && note != "" {
			t.Errorf("marks in %q", note)
		}
	}
	if es, _, _ := src.Between(from, to); !es[2].Start.Equal(late) || es[2].End.Sub(es[2].Start) != time.Hour {
		t.Errorf("not moved: %+v", es[2])
	}
	form(func() { src.New("web-2", at, 50*time.Minute) })
}

func TestAgendaRefused(t *testing.T) {
	b, _, _ := serveRemoteAs(t, true)
	src := b.Agenda()
	told := make(chan string, 4)
	src.OnChange(func(n string) { told <- n })
	from := agenda.Day(time.Now())
	src.Between(from, from.AddDate(0, 0, 5))
	select {
	case <-told:
	case <-time.After(5 * time.Second):
		t.Fatal("nothing told")
	}
	if _, known, err := src.Between(from, from.AddDate(0, 0, 5)); known || err == nil {
		t.Errorf("known %v, %v", known, err)
	}
}

// Looking at many weeks keeps only the last.
func TestAgendaForgets(t *testing.T) {
	b, p, _ := serveRemoteAs(t, true)
	p.set("graph.microsoft.com/v1.0/me/calendarView?", `{"value":[]}`)
	src := b.Agenda()
	from := agenda.Day(time.Now())
	for i := range 40 {
		src.Between(from.AddDate(0, 0, 7*i), from.AddDate(0, 0, 7*i+7))
		eventually(t, "never read", func() bool {
			_, known, _ := src.Between(from.AddDate(0, 0, 7*i), from.AddDate(0, 0, 7*i+7))
			return known
		})
	}
	b.cal.mu.Lock()
	defer b.cal.mu.Unlock()
	if len(b.cal.spans) > spansKept {
		t.Errorf("%d stretches kept", len(b.cal.spans))
	}
}
