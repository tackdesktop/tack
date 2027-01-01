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

func TestMeetings(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	p.set("graph.microsoft.com/v1.0/me/calendarView?", `{"value":[]}`)
	agenda := func() string {
		if err := b.readCalendar(context.Background(), time.Now()); err != nil {
			t.Fatal(err)
		}
		return string(b.sess.World.Latest(calConv, 1)[0].Blocks)
	}
	if a := agenda(); !strings.Contains(a, calNew) || strings.Contains(a, calMove) {
		t.Fatalf("buttons over an empty agenda: %s", a)
	}
	click := func(action string) string {
		t.Helper()
		b.clicked(calConv, "1", action, action, "web-1")
		b.media1.Lock()
		defer b.media1.Unlock()
		for id := range b.forms {
			return id
		}
		t.Fatal("no form")
		return ""
	}
	sent := func(method, part string) (out []map[string]any) {
		p.mu.Lock()
		defer p.mu.Unlock()
		for i, a := range p.asked {
			if strings.HasPrefix(a, method+" ") && strings.HasSuffix(a, part) {
				var o map[string]any
				_ = json.Unmarshal([]byte(p.sent[i]), &o)
				out = append(out, o)
			}
		}
		return out
	}
	tomorrow := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	state := func(date, title string) string {
		return fmt.Sprintf(`{"values":{"title":{"v":{"value":%q}},"day":{"v":{"selected_date":%q}},"time":{"v":{"selected_time":"14:30"}},"length":{"v":{"selected_option":{"value":"45"}}},
			"guests":{"v":{"selected_users":[%q]}},"online":{"v":{"selected_options":[{"value":"on"}]}},"text":{"v":{"value":"pauta"}}}}`, title, date, b.userID("8:orgid:ana"))
	}
	p.set("fetchShortProfile", `{"value":[{"mri":"8:orgid:ana","displayName":"Ana Modelo","email":"ana@contoso.example"}]}`)

	id := click(calNew)
	for _, c := range []struct{ state, wrong string }{{state(tomorrow, " "), "title"}, {state("2020-01-01", "Revisão"), "time"}, {state("", "Revisão"), "day"}, {state(tomorrow, "Revisão"), "title"}} { // the last: Graph refuses
		r := call("views.submit", "view_id", id, "state", c.state)
		if e, _ := r["errors"].(map[string]any); e[c.wrong] == nil {
			t.Errorf("%s: %v", c.wrong, r)
		}
	}
	p.set("POST graph.microsoft.com/v1.0/me/events", `{"id":"novo"}`)
	before := len(sent("POST", "/me/events"))
	if r := call("views.submit", "view_id", id, "state", state(tomorrow, "Revisão")); r["ok"] != true {
		t.Fatal(r)
	}
	made := sent("POST", "/me/events")
	if len(made) != before+1 {
		t.Fatalf("%d requests", len(made))
	}
	m := made[len(made)-1]
	raw, _ := json.Marshal(m)
	if m["subject"] != "Revisão" || m["isOnlineMeeting"] != true || m["start"].(map[string]any)["dateTime"] != tomorrow+"T14:30:00" || m["end"].(map[string]any)["dateTime"] != tomorrow+"T15:15:00" ||
		m["start"].(map[string]any)["timeZone"] != localZone() || !strings.Contains(string(raw), "ana@contoso.example") {
		t.Errorf("made %s", raw)
	}
	if r := call("views.submit", "view_id", id, "state", state(tomorrow, "Revisão")); r["error"] != "view_not_found" || len(sent("POST", "/me/events")) != before+1 {
		t.Errorf("made twice: %v", r)
	}

	// a huddle for later starts with who is in the conversation, and always has its link
	b.introduce([]string{"28:app"})
	if _, ok := b.person(b.userID("28:app")); !ok {
		t.Fatal("the app isn't known")
	}
	b.Agenda().Huddle("web-1", "#deploys", []string{demo.SelfID, b.userID("8:orgid:ana"), b.userID("28:app"), "U0NOBODY"})
	b.media1.Lock()
	id = ""
	for id = range b.forms {
	}
	form, _ := json.Marshal(b.forms[id].time.blocks(0, time.Now()))
	b.media1.Unlock()
	if f := string(form); !strings.Contains(f, `"initial_users":["`+b.userID("8:orgid:ana")+`"]`) || !strings.Contains(f, `"initial_value":"#deploys"`) || strings.Contains(f, `"online"`) {
		t.Errorf("the huddle's form: %s", f)
	}
	p.set("POST graph.microsoft.com/v1.0/me/events", `{"id":"huddle"}`)
	if r := call("views.submit", "view_id", id, "state", strings.Replace(state(tomorrow, "#deploys"), `[{"value":"on"}]`, "[]", 1)); r["ok"] != true {
		t.Fatal(r)
	}
	made = sent("POST", "/me/events")
	if m := made[len(made)-1]; m["isOnlineMeeting"] != true || m["subject"] != "#deploys" {
		t.Errorf("the huddle %v", m)
	}
	if a := agenda(); !strings.Contains(a, "Huddle agendado") {
		t.Errorf("nobody says it: %s", a)
	}
	p.set("POST graph.microsoft.com/v1.0/me/events", `{"id":"novo"}`)

	// only what the viewer made moves, and keeps its length
	at := time.Now().Add(time.Hour)
	ev := func(id string, mine bool) string {
		f := func(t time.Time) string { return t.UTC().Format(calWall) }
		return fmt.Sprintf(`{"id":%q,"subject":%q,"isOrganizer":%v,"start":{"dateTime":%q},"end":{"dateTime":%q}}`, id, id, mine, f(at), f(at.Add(20*time.Minute)))
	}
	p.set("graph.microsoft.com/v1.0/me/calendarView?", `{"value":[`+ev("de-outro", false)+","+ev("minha", true)+`]}`)
	if a := agenda(); !strings.Contains(a, calMove) {
		t.Fatalf("nothing to move: %s", a)
	}
	id = click(calMove)
	p.set("PATCH graph.microsoft.com/v1.0/me/events/minha", `{}`)
	if r := call("views.submit", "view_id", id, "state", `{"values":{"which":{"v":{"selected_option":{"value":"0"}}},"day":{"v":{"selected_date":"`+tomorrow+`"}},"time":{"v":{"selected_time":"09:00"}}}}`); r["ok"] != true {
		t.Fatal(r)
	}
	moved := sent("PATCH", "/me/events/minha")
	if len(moved) != 1 || moved[0]["end"].(map[string]any)["dateTime"] != tomorrow+"T09:20:00" || moved[0]["subject"] != nil {
		t.Errorf("moved %v", moved)
	}

	// cancelling asks which: nothing is chosen beforehand
	id = click(calDrop)
	p.set("POST graph.microsoft.com/v1.0/me/events/minha/cancel", "null")
	if r := call("views.submit", "view_id", id, "state", `{"values":{}}`); r["error"] != "validation_failed" || len(sent("POST", "/cancel")) != 0 {
		t.Fatalf("cancelled without being told which: %v", r)
	}
	if r := call("views.submit", "view_id", id, "state", `{"values":{"which":{"v":{"selected_option":{"value":"0"}}},"text":{"v":{"value":"fica para depois"}}}}`); r["ok"] != true {
		t.Fatal(r)
	}
	if c := sent("POST", "/me/events/minha/cancel"); len(c) != 1 || c[0]["comment"] != "fica para depois" {
		t.Errorf("cancelled %v", c)
	}
}

func TestNextDays(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.Local)
	ev := func(days int, title string) (e calEvent) {
		at := now.AddDate(0, 0, days)
		e.Subject, e.Start.DateTime, e.End.DateTime = title, at.UTC().Format(calWall), at.Add(time.Hour).UTC().Format(calWall)
		return e
	}
	gone := ev(3, "Cancelada")
	gone.Cancelled = true
	raw, _ := json.Marshal(nextDays(now, []calEvent{ev(0, "Hoje mesmo"), ev(1, "Amanhã cedo"), ev(2, "Depois <de> amanhã"), ev(2, "Outra"), gone, ev(4, "Mais longe")}))
	s := string(raw)
	if strings.Contains(s, "Hoje mesmo") || strings.Contains(s, "Amanhã cedo") || strings.Contains(s, "Cancelada") || strings.Count(s, "segunda, 28 de dezembro") != 1 || !strings.Contains(s, "10:00–11:00") || !strings.Contains(s, "quarta, 30 de dezembro") {
		t.Errorf("%s", s)
	}
	if got := nextDays(now, []calEvent{ev(1, "x")}); len(got) != 0 {
		t.Errorf("nothing ahead: %v", got)
	}
	var many []calEvent
	for range 50 {
		many = append(many, ev(3, strings.Repeat("longa ", 30)))
	}
	for _, b := range nextDays(now, many) {
		if x, ok := b.(obj)["text"].(obj); ok && len(x["text"].(string)) > 3000 {
			t.Error("a text over Slack's limit")
		}
	}
}

func TestCalendarWrites(t *testing.T) {
	const g = "https://graph.microsoft.com/v1.0/me/"
	for _, c := range []struct {
		method, url string
		want        bool
	}{{"POST", g + "events", true}, {"PATCH", g + "events/a%3D", true}, {"POST", g + "events/a%3D/accept", true}, {"POST", g + "events/a%3D/cancel", true},
		{"DELETE", g + "events/a%3D", false}, {"POST", g + "events/a%3D/forward", false}, {"PATCH", g + "events/a/instances", false}, {"PATCH", g + "messages/a", false}, {"POST", g + "sendMail", false}, {"PATCH", g + "events", false}} {
		if got := allowedGraph(c.method, c.url, true); got != c.want {
			t.Errorf("%s %s: %v", c.method, c.url, got)
		}
		if allowedGraph(c.method, c.url, false) {
			t.Errorf("%s %s while only reading", c.method, c.url)
		}
	}
}

// What was done shows where the buttons are, right away, though Graph's list
// doesn't have it yet.
func TestMeetingIsConfirmed(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	p.set("graph.microsoft.com/v1.0/me/calendarView?", `{"value":[]}`)
	p.set("fetchShortProfile", `{"value":[{"mri":"8:orgid:ana","displayName":"Ana Modelo","email":"ana@contoso.example"}]}`)
	p.set("POST graph.microsoft.com/v1.0/me/events", `{"id":"novo","webLink":"https://outlook.example/novo","onlineMeeting":{"joinUrl":"https://teams.example/j"},"attendees":[{"type":"required","emailAddress":{"address":"ana@contoso.example","name":"Ana Modelo"}}]}`)
	p.set("PATCH graph.microsoft.com/v1.0/me/events/novo", `{"id":"novo"}`)
	p.set("POST graph.microsoft.com/v1.0/me/events/novo/cancel", `null`)
	if err := b.readCalendar(context.Background(), time.Now()); err != nil {
		t.Fatal(err)
	}
	shown := func() string {
		if err := b.readCalendar(context.Background(), time.Now()); err != nil { // the old list doesn't undo it
			t.Fatal(err)
		}
		return string(b.sess.World.Latest(calConv, 1)[0].Blocks)
	}
	send := func(action, value, state string) {
		t.Helper()
		b.clicked(calConv, "1", action, value, "web-1")
		b.media1.Lock()
		id := ""
		for id = range b.forms {
		}
		b.media1.Unlock()
		if r := call("views.submit", "view_id", id, "state", state); r["ok"] != true {
			t.Fatalf("%s: %v", action, r)
		}
	}
	for _, days := range []int{1, 40} { // the second is further than the agenda goes
		day := time.Now().AddDate(0, 0, days)
		when := func(at string) string {
			return fmt.Sprintf(`"day":{"v":{"selected_date":%q}},"time":{"v":{"selected_time":%q}},"length":{"v":{"selected_option":{"value":"30"}}}`, day.Format("2006-01-02"), at)
		}
		send(calNew, calNew, fmt.Sprintf(`{"values":{"title":{"v":{"value":"Revisão"}},"guests":{"v":{"selected_users":[%q]}},%s}}`, b.userID("8:orgid:ana"), when("14:30")))
		at := func(h, m int) string {
			return fmt.Sprintf(`"start":{"date_time":%d}`, time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, time.Local).Unix())
		}
		s := shown()
		if !strings.Contains(s, "Reunião criada.* 1 pessoa foi convidada.") || !strings.Contains(s, at(14, 30)) || !strings.Contains(s, "https://outlook.example/novo") || strings.Contains(s, `"value":"novo"`) != (days > 2) || strings.Count(s, `"type":"event"`) != 1 {
			t.Fatalf("in %d days, made: %s", days, s)
		}
		send(calMove, "novo", `{"values":{"which":{"v":{"selected_option":{"value":"0"}}},`+when("16:00")+`}}`)
		if s = shown(); !strings.Contains(s, "Era "+day.Format("02/01")+" às 14:30") || !strings.Contains(s, at(16, 0)) || strings.Contains(s, at(14, 30)) {
			t.Fatalf("in %d days, moved: %s", days, s)
		}
		send(calDrop, "novo", `{"values":{"which":{"v":{"selected_option":{"value":"0"}}}}}`)
		if s = shown(); !strings.Contains(s, "Reunião cancelada:* Revisão, "+day.Format("02/01")+" às 16:00") || strings.Contains(s, `"type":"event"`) {
			t.Fatalf("in %d days, cancelled: %s", days, s)
		}
	}
	b.cal.mu.Lock()
	b.cal.done.at = time.Now().Add(-2 * time.Hour)
	b.cal.mu.Unlock()
	if s := shown(); strings.Contains(s, "cancelada") {
		t.Error("still there an hour later")
	}
}
