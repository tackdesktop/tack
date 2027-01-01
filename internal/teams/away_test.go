package teams

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// Who is out of the office shows until when, as in Slack: from their calendar,
// or from what they wrote.
func TestOutUntil(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	now := time.Now().Truncate(time.Minute)
	at := func(d time.Duration) string { return now.Add(d).UTC().Format(calWall) }
	p.set("POST graph.microsoft.com/v1.0/me/calendar/getSchedule", fmt.Sprintf(`{"value":[{"scheduleId":"ana@contoso.example","scheduleItems":[
		{"status":"oof","start":{"dateTime":%q},"end":{"dateTime":%q}},{"status":"oof","start":{"dateTime":%q},"end":{"dateTime":%q}},
		{"status":"busy","start":{"dateTime":%q},"end":{"dateTime":%q}},{"status":"oof","start":{"dateTime":%q},"end":{"dateTime":%q}}]}]}`,
		at(-time.Hour), at(time.Hour), at(time.Hour), at(97*time.Minute), at(97*time.Minute), at(3*time.Hour), at(5*time.Hour), at(6*time.Hour)))
	shown := func() (string, int64) {
		u := call("users.info", "user", b.userID("8:orgid:ana"))["user"].(map[string]any)["profile"].(map[string]any)
		end, _ := u["status_expiration"].(float64)
		return fmt.Sprint(u["status_text"], " ", u["status_emoji"]), int64(end)
	}
	presenceIs := func(more string) {
		p.set("POST /presence/getpresence/", `[{"mri":"8:orgid:ana","presence":{"availability":"Available","activity":"Available"`+more+`}}]`)
		if err := b.presences(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	asked := func() int { return p.count("getSchedule") }
	presenceIs(`,"calendarData":{"isOutOfOffice":true}`)
	eventually(t, "nobody says until when", func() bool { _, end := shown(); return end != 0 })
	if text, end := shown(); text != "Fora do escritório :no_entry:" || end != now.Add(97*time.Minute).Unix() {
		t.Errorf("%s until %v", text, time.Unix(end, 0))
	}
	eventually(t, "it goes on looking", func() bool { return !b.backing.Load() })
	n := asked()
	if presenceIs(`,"calendarData":{"isOutOfOffice":true}`); asked() != n {
		t.Error("the calendar is asked for again at once")
	}
	if _, end := shown(); end != now.Add(97*time.Minute).Unix() {
		t.Error("the end is forgotten")
	}
	back := now.Add(48 * time.Hour)
	presenceIs(`,"calendarData":{"isOutOfOffice":true,"outOfOfficeNote":{"expiry":"` + back.UTC().Format(time.RFC3339) + `"}}`)
	if _, end := shown(); end != back.Unix() {
		t.Errorf("their own word: until %v", time.Unix(end, 0))
	}
	presenceIs(`,"note":{"message":"no cliente","expiry":"` + back.UTC().Format(time.RFC3339) + `"}`)
	if text, end := shown(); text != "no cliente :speech_balloon:" || end != back.Unix() {
		t.Errorf("a message: %s until %v", text, time.Unix(end, 0))
	}
	away := func() string {
		u := call("users.info", "user", b.userID("8:orgid:ana"))["user"].(map[string]any)["profile"].(map[string]any)
		return fmt.Sprint(u["status_text_canonical"], " ", u["ooo_message"])
	}
	if got := away(); got != "<nil> <nil>" {
		t.Errorf("at work: %s", got)
	}
	presenceIs(`,"note":{"message":"volto logo","expiry":"` + now.Add(time.Hour).UTC().Format(time.RFC3339) + `"},"calendarData":{"isOutOfOffice":true,
		"outOfOfficeNote":{"message":"<p>De f&eacute;rias.</p><p>Fale com a <b>Bia</b>.</p>","expiry":"` + back.UTC().Format(time.RFC3339) + `"}}`)
	if text, end := shown(); text != "volto logo :speech_balloon:" || end != back.Unix() {
		t.Errorf("away, with a message: %s until %v", text, time.Unix(end, 0))
	}
	if got := away(); got != `Out of office [{"elements":[{"elements":[{"text":"De férias.\nFale com a Bia.","type":"text"}],"type":"rich_text_section"}],"type":"rich_text"}]` {
		t.Errorf("away: %s", got)
	}
	presenceIs("")
	if got := away(); got != "<nil> <nil>" {
		t.Errorf("back: %s", got)
	}
	if text, end := shown(); text != "<nil> <nil>" || end != 0 {
		t.Errorf("back at work: %q until %d", text, end)
	}
}

func TestOutUntilTheLastDay(t *testing.T) {
	var s whenBusy
	day := time.Date(2026, 5, 4, 0, 0, 0, 0, time.Local)
	s.Items = append(s.Items, struct {
		Status string  `json:"status"`
		Start  calTime `json:"start"`
		End    calTime `json:"end"`
	}{"oof", calTime{day.UTC().Format(calWall)}, calTime{day.AddDate(0, 0, 2).UTC().Format(calWall)}})
	if got, want := s.outUntil(day.Add(10*time.Hour)), day.AddDate(0, 0, 2).Add(-time.Minute); !got.Equal(want) {
		t.Errorf("until %v, not %v", got, want)
	}
	if got := s.outUntil(day.AddDate(0, 0, 3)); !got.IsZero() {
		t.Errorf("not away, but until %v", got)
	}
}

// The automatic reply is text, a line for each of its own.
func TestReplyText(t *testing.T) {
	for in, want := range map[string]string{
		"": "", " \n ": "", "Volto dia 5.\r\n\r\n\r\nAbraço": "Volto dia 5.\n\nAbraço",
		"<div>Ana &amp; Bia<br>até logo</div>": "Ana & Bia\naté logo", "1 < 2": "1 < 2",
	} {
		if got := replyText(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

// Who chose not to be disturbed has their notifications paused, as in Slack.
func TestPausedByPresence(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	paused := func() bool {
		u := call("dnd.teamInfo", "users", b.userID("8:orgid:ana"))["users"].(map[string]any)[b.userID("8:orgid:ana")].(map[string]any)
		from, _ := u["next_dnd_start_ts"].(float64)
		to, _ := u["next_dnd_end_ts"].(float64)
		now := float64(time.Now().Unix())
		return from <= now && now < to
	}
	for _, c := range []struct {
		state string
		want  bool
	}{{"Available", false}, {"DoNotDisturb", true}, {"DoNotDisturb", true}, {"Busy", false}} {
		p.set("POST /presence/getpresence/", fmt.Sprintf(`[{"mri":"8:orgid:ana","presence":{"availability":%q,"activity":%q}}]`, c.state, c.state))
		if err := b.presences(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := paused(); got != c.want {
			t.Errorf("%s: paused %v", c.state, got)
		}
	}
}
