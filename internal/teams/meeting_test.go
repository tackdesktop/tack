package teams

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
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
}

func TestCalendarWrites(t *testing.T) {
	const g = "https://graph.microsoft.com/v1.0/me/"
	for _, c := range []struct {
		method, url string
		want        bool
	}{{"POST", g + "events", true}, {"PATCH", g + "events/a%3D", true}, {"POST", g + "events/a%3D/accept", true},
		{"DELETE", g + "events/a%3D", false}, {"POST", g + "events/a%3D/forward", false}, {"PATCH", g + "events/a/instances", false}, {"PATCH", g + "messages/a", false}, {"POST", g + "sendMail", false}, {"PATCH", g + "events", false}} {
		if got := allowedGraph(c.method, c.url, true); got != c.want {
			t.Errorf("%s %s: %v", c.method, c.url, got)
		}
		if allowedGraph(c.method, c.url, false) {
			t.Errorf("%s %s while only reading", c.method, c.url)
		}
	}
}
