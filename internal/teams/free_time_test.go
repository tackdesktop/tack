package teams

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/store"
)

func TestFreeTimes(t *testing.T) {
	at := func(d, h, m int) time.Time { return time.Date(2026, 12, d, h, m, 0, 0, time.Local) } // the 28th is a Monday
	nine := workDay{from: 9 * time.Hour, to: 18 * time.Hour}
	list := func(ts []time.Time) string {
		var out []string
		for _, x := range ts {
			out = append(out, x.Format("02 15:04"))
		}
		return strings.Join(out, ", ")
	}
	for _, c := range []struct {
		name   string
		from   time.Time
		length time.Duration
		busy   []busySpan
		day    workDay
		want   string
	}{
		{"nobody busy, from Saturday on", at(26, 10, 0), time.Hour, nil, nine, "28 09:00, 28 13:00, 29 09:00, 29 13:00, 30 09:00, 30 13:00"},
		{"not before now, nor over the end of the day", at(28, 16, 30), 90 * time.Minute, nil, nine, "28 16:30, 29 09:00, 29 13:00, 30 09:00, 30 13:00, 31 09:00"},
		{"around what is busy, touching it", at(28, 8, 0), 30 * time.Minute, []busySpan{{at(28, 9, 0), at(28, 10, 0)}, {at(28, 10, 30), at(28, 17, 0)}, {at(29, 0, 0), at(30, 0, 0)}}, nine, "28 10:00, 28 17:00, 30 09:00, 30 13:00, 31 09:00, 31 13:00"},
		{"the viewer's own week", at(28, 8, 0), time.Hour, nil, workDay{days: []time.Weekday{time.Wednesday}, from: 13*time.Hour + 15*time.Minute, to: 15 * time.Hour}, "30 13:30"},
		{"longer than the day", at(28, 8, 0), 10 * time.Hour, nil, nine, ""},
	} {
		got := list(freeTimes(c.from, c.length, c.busy, c.day))
		if c.name == "the viewer's own week" { // and the next one's
			got, _, _ = strings.Cut(got, ", ")
		}
		if got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

// From the form: look for a time, take one, and make the meeting then, with
// what was typed before.
func TestLookForATime(t *testing.T) {
	b, p, _ := serveRemoteAs(t, true)
	p.set("graph.microsoft.com/v1.0/me/calendarView?", `{"value":[]}`)
	p.set("fetchShortProfile", `{"value":[{"mri":"8:orgid:ana","displayName":"Ana Modelo","email":"ana@contoso.example"},{"mri":"8:orgid:me","displayName":"Eu","email":"eu@contoso.example"}]}`)
	if err := b.readCalendar(context.Background(), time.Now()); err != nil {
		t.Fatal(err)
	}
	b.remote.me.Email = "eu@contoso.example"
	c, err := b.Session().NewClient()
	if err != nil {
		t.Fatal(err)
	}
	svc := core.New(c, store.New(t.TempDir()))
	t.Cleanup(svc.Shutdown)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := svc.Boot(ctx); err != nil {
		t.Fatal(err)
	}
	svc.SetRealtime(true)
	eventually(t, "no socket", func() bool { return b.Session().FS.Sockets() > 0 })
	ix := svc.Interactive()
	views, stop := ix.Subscribe()
	defer stop()
	var form *core.View
	next := func(kind, with string) (id, blocks string) {
		t.Helper()
		for {
			select {
			case e := <-views:
				if e.Kind == kind {
					raw, _ := json.Marshal(e.View.Blocks)
					if strings.Contains(string(raw), with) {
						form = e.View
						return e.View.ID, string(raw)
					}
				}
			case <-ctx.Done():
				t.Fatalf("no %s with %s", kind, with)
			}
		}
	}
	agenda := b.sess.World.Latest(calConv, 1)[0]
	if _, err := ix.BlockActionSend(ctx, core.BlockAction{ServiceID: agenda.BotID, Container: core.ActionContainer{Type: "message", ChannelID: calConv, MessageTS: agenda.TS},
		Action: json.RawMessage(`{"type":"button","action_id":"` + calNew + `","block_id":"calbuttons","value":"` + calNew + `"}`)}); err != nil {
		t.Fatal(err)
	}
	id, _ := next("opened", calFree)
	day := dayStart(time.Now()).AddDate(0, 0, 7)
	for day.Weekday() != time.Tuesday {
		day = day.AddDate(0, 0, 1)
	}
	values := func(guests, dayID, on, timeID, at string) string {
		return fmt.Sprintf(`{"title":{"v":{"value":"Revisão"}},%q:{"v":{"selected_date":%q}},%q:{"v":{"selected_time":%q}},"length":{"v":{"selected_option":{"value":"60"}}},"guests":{"v":{"selected_users":[%s]}}}`, dayID, on, timeID, at, guests)
	}
	click := func(action, value, state string) {
		t.Helper()
		act := ix.ViewContainer(form)
		act.State, act.Action = json.RawMessage(state), json.RawMessage(fmt.Sprintf(`{"type":"button","action_id":%q,"block_id":"free","value":%q}`, action, value))
		if _, err := ix.BlockActionSend(ctx, act); err != nil {
			t.Fatal(err)
		}
	}
	on := day.Format("2006-01-02")
	click(calFree, calFree, values("", "day", on, "time", "10:00"))
	next("updated", "Escolha os convidados")
	ana := `"` + b.userID("8:orgid:ana") + `"`
	click(calFree, calFree, values(ana, "day", on, "time", "10:00"))
	next("updated", "não mostrou") // Graph refuses

	utc := func(h int) string { return day.Add(time.Duration(h) * time.Hour).UTC().Format(calWall) }
	p.set("POST graph.microsoft.com/v1.0/me/calendar/getSchedule", fmt.Sprintf(`{"value":[
		{"scheduleId":"eu@contoso.example","scheduleItems":[{"status":"busy","start":{"dateTime":%q},"end":{"dateTime":%q}}],"workingHours":{"daysOfWeek":["monday","tuesday"],"startTime":"08:00:00.0000000","endTime":"17:00:00.0000000"}},
		{"scheduleId":"ana@contoso.example","scheduleItems":[{"status":"free","start":{"dateTime":%q},"end":{"dateTime":%q}},{"status":"tentative","start":{"dateTime":%q},"end":{"dateTime":%q}}]}]}`,
		utc(8), utc(9), utc(9), utc(10), utc(13), utc(15)))
	click(calFree, calFree, values(ana, "day", on, "time", "10:00"))
	_, found := next("updated", "Livres para todos")
	want := day.Add(9 * time.Hour)
	if !strings.Contains(found, fmt.Sprintf(`"value":"%d"`, want.Unix())) || strings.Contains(found, fmt.Sprintf(`"value":"%d"`, day.Add(13*time.Hour).Unix())) || strings.Contains(found, "unseen") {
		t.Errorf("found %s", found[strings.Index(found, "freenote"):])
	}
	click(calPick+"_0", fmt.Sprint(want.Unix()), values(ana, "day", on, "time", "10:00"))
	_, set := next("updated", "day~1")
	if !strings.Contains(set, `"initial_time":"09:00"`) || !strings.Contains(set, `"initial_date":"`+on+`"`) {
		t.Errorf("the time taken isn't in the form: %s", set)
	}
	// what is wrong is said where the form has it now
	if res, err := ix.SubmitView(ctx, id, json.RawMessage(values(ana, "day~1", "2020-01-01", "time~1", "09:00"))); err != nil || res.Errors["time~1"] == "" {
		t.Errorf("a time that is over: %+v %v", res, err)
	}
	p.set("POST graph.microsoft.com/v1.0/me/events", `{"id":"novo"}`)
	if res, err := ix.SubmitView(ctx, id, json.RawMessage(values(ana, "day~1", on, "time~1", "09:00"))); err != nil || len(res.Errors) > 0 {
		t.Fatalf("%+v %v", res, err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	last := p.sent[len(p.sent)-1]
	for i, a := range p.asked {
		if strings.HasPrefix(a, "POST ") && strings.HasSuffix(a, "/me/events") {
			last = p.sent[i]
		}
	}
	if !strings.Contains(last, on+"T09:00:00") || !strings.Contains(last, "Revisão") || !strings.Contains(last, "ana@contoso.example") {
		t.Errorf("made %s", last)
	}
}
