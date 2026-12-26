package teams

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/demo"
)

func TestCalendar(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	ctx := context.Background()
	day := time.Now()
	noon := time.Date(day.Year(), day.Month(), day.Day(), 12, 0, 0, 0, day.Location())
	event := func(id, subject string, at time.Time, more string) string {
		f := func(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05") + ".0000000" }
		return fmt.Sprintf(`{"id":%q,"subject":%q,"start":{"dateTime":%q},"end":{"dateTime":%q},"isReminderOn":true,"reminderMinutesBeforeStart":10,
			"organizer":{"emailAddress":{"name":"Fora da Silva","address":"fora@outra.example"}},
			"attendees":[{"type":"required","status":{"response":"none"},"emailAddress":{"address":"Alex@contoso.example"}},
				{"type":"required","status":{"response":"accepted"},"emailAddress":{"name":"Fora da Silva","address":"fora@outra.example"}},
				{"type":"resource","status":{"response":"accepted"},"emailAddress":{"address":"sala@contoso.example"}}],
			"onlineMeeting":{"joinUrl":"https://teams.microsoft.com/l/meetup-join/x/0"},"responseStatus":{"response":"notResponded"}%s}`, id, subject, f(at), f(at.Add(30*time.Minute)), more)
	}
	serve := func(events ...string) {
		p.set("graph.microsoft.com/v1.0/me/calendarView?", `{"value":[`+strings.Join(events, ",")+`]}`)
	}
	daily := event("ev/1=", "Daily", noon, "")
	// a colleague is the one already here, not somebody new
	var colleague calEvent
	if err := json.Unmarshal([]byte(`{"organizer":{"emailAddress":{"address":"apelido@contoso.example"}}}`), &colleague); err != nil {
		t.Fatal(err)
	}
	b.meetGuests(ctx, []calEvent{colleague})
	if id := b.guest(colleague.Organizer); id != b.userID("8:orgid:ana") {
		t.Errorf("the colleague is %s, %q", id, b.nameOf(id))
	}
	p.set("fetchShortProfile?isMailAddress=true", `{"value":[]}`)
	serve(daily, event("ev2", "Cancelada", noon, `,"isCancelled":true`), event("ev3", "Recusada", noon.Add(time.Hour), `,"responseStatus":{"response":"declined"}`),
		strings.Replace(event("ev4", "Feriado", time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC), `,"isAllDay":true`), `"responseStatus"`, `"x"`, 1))
	if err := b.readCalendar(ctx, noon.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	agenda := func() string {
		t.Helper()
		m := b.sess.World.Latest(calConv, 50)
		if len(m) == 0 {
			t.Fatal("no agenda")
		}
		return string(m[0].Blocks)
	}
	a := agenda()
	if !strings.Contains(a, `"Daily"`) || !strings.Contains(a, "Feriado (dia inteiro)") || strings.Contains(a, "Cancelada") || strings.Contains(a, "Recusada") {
		t.Errorf("agenda: %s", a)
	}
	if !strings.Contains(a, `"attendee_count":2`) || !strings.Contains(a, `"rsvp":"needs_action","user_id":"`+demo.SelfID+`"`) || strings.Contains(a, "Nenhuma reunião.\n") {
		t.Errorf("guests: %s", a)
	}
	who := b.guest(calPerson{Email: struct {
		Address string `json:"address"`
		Name    string `json:"name"`
	}{Address: "FORA@outra.example"}})
	if b.nameOf(who) != "Fora da Silva" || !strings.Contains(a, `"organizer":{"user_id":"`+who+`"}`) {
		t.Errorf("the organizer is %s, %q", who, b.nameOf(who))
	}
	if r := call("conversations.info", "channel", calConv); fmt.Sprint(r["channel"].(map[string]any)["unread_count"]) == "1" {
		t.Error("the agenda is unread")
	}

	// a reminder, once
	n := len(b.sess.World.Latest(calConv, 50))
	b.remind(noon.Add(-11 * time.Minute))
	if got := len(b.sess.World.Latest(calConv, 50)); got != n {
		t.Fatal("reminded too early")
	}
	b.remind(noon.Add(-10 * time.Minute))
	b.remind(noon.Add(-9 * time.Minute))
	msgs := b.sess.World.Latest(calConv, 50)
	last := msgs[len(msgs)-1]
	if len(msgs) != n+1 || last.Text != "Daily começa em 10 minutos" {
		t.Fatalf("%d messages, the last %q", len(msgs), last.Text)
	}

	// the answer
	answer := func(rsvp string) bool {
		return call("calendar.event.rsvp", "event_id", "ev/1=", "rsvp", rsvp, "channel", calConv, "message_ts", last.TS)["ok"] == true
	}
	if answer("accepted") {
		t.Fatal("accepted though Graph refused")
	}
	p.set("POST graph.microsoft.com/v1.0/me/events/ev/1=/accept", "null")
	if !answer("accepted") {
		t.Fatal("refused")
	}
	mine := `"rsvp":"accepted","user_id":"` + demo.SelfID + `"`
	if m, _ := b.sess.World.Message(calConv, last.TS); !strings.Contains(agenda(), mine) || !strings.Contains(string(m.Blocks), mine) {
		t.Errorf("not shown: %s", m.Blocks)
	}
	if answer("talvez") || call("calendar.event.rsvp", "event_id", "outro", "rsvp", "accepted", "channel", calConv, "message_ts", last.TS)["ok"] == true {
		t.Error("answered what isn't there")
	}

	// cancelled since: the reminder says so
	serve(event("ev/1=", "Daily", noon, `,"isCancelled":true`))
	if err := b.readCalendar(ctx, noon); err != nil {
		t.Fatal(err)
	}
	if m, _ := b.sess.World.Message(calConv, last.TS); !strings.Contains(string(m.Blocks), `"status":"cancelled"`) || strings.Contains(agenda(), "Daily") {
		t.Errorf("still on: %s", m.Blocks)
	}
	if !json.Valid([]byte(agenda())) {
		t.Error("blocks aren't JSON")
	}
}

func TestStartsIn(t *testing.T) {
	for d, want := range map[time.Duration]string{-time.Minute: "começou agora", 70 * time.Second: "começa em 1 minuto", 15 * time.Minute: "começa em 15 minutos", time.Hour: "começa em 1 h", 90 * time.Minute: "começa em 1 h 30 min"} {
		if got := startsIn(d); got != want {
			t.Errorf("%v: %s", d, got)
		}
	}
}
