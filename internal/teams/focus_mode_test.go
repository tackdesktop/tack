package teams

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Focus mode asks Teams not to disturb the viewer, on every device, and is over here when that
// is ended there.
func TestFocusMode(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	p.set("PUT /v1/me/forceavailability/", "null")
	const pref = "focus_mode_expiration_ts"
	turn := func(at int64) map[string]any {
		return call("users.prefs.set", "name", pref, "value", strconv.FormatInt(at, 10))
	}
	on := func() bool {
		v, _ := strconv.ParseFloat(fmt.Sprint(call("users.prefs.get")["prefs"].(map[string]any)[pref]), 64)
		return int64(v) > time.Now().Unix()
	}
	paused := func() (on bool, by string) {
		r := call("dnd.info")
		st, _ := r["dnd_profile_status"].(map[string]any)
		by, _ = st["type"].(string)
		return r["snooze_enabled"] == true, by
	}
	asked := func() string { return p.lastOf("PUT", "forceavailability") }
	there := func(state string, until time.Time) {
		forced := "null"
		if state != "" {
			forced = `{"availability":"` + state + `","expiry":"` + until.UTC().Format(time.RFC3339) + `"}`
		}
		p.set("/v1/presence/getpresence/", `[{"mri":"`+b.tenant.Self+`","presence":{"availability":"Available","activity":"Available","forcedAvailability":`+forced+`}}]`)
		b.readOwn(context.Background())
	}

	end := time.Now().Add(time.Hour).Truncate(time.Second)
	if turn(end.Unix())["ok"] != true || !on() {
		t.Fatal("it isn't on")
	}
	if got := asked(); !strings.Contains(got, "DoNotDisturb") || !strings.Contains(got, end.UTC().Format("15:04:05")) {
		t.Errorf("Teams was asked for %q", got)
	}
	if ok, by := paused(); !ok || by != "focus_mode" {
		t.Errorf("paused %v, by %q", ok, by)
	}
	there("DoNotDisturb", end)
	if !on() {
		t.Error("Teams agrees, and it is off")
	}
	if turn(0)["ok"] != true || on() {
		t.Error("it is still on")
	}
	if ok, _ := paused(); ok || strings.Contains(asked(), "DoNotDisturb") {
		t.Errorf("turned off, paused %v; Teams was asked for %q", ok, asked())
	}

	// without an end, and ended on the phone
	turn(9999999999)
	if left := time.Until(b.Standing().Until); left < 6*24*time.Hour || left > 8*24*time.Hour {
		t.Errorf("asked for %v of it", left)
	}
	if n, _ := call("dnd.info")["snooze_endtime"].(float64); n != 9999999999 {
		t.Errorf("it says it ends at %v", n)
	}
	n := p.count("forceavailability")
	if b.keepFocus(); p.count("forceavailability") != n {
		t.Error("asked for more of it too soon")
	}
	there("DoNotDisturb", time.Now().Add(time.Hour))
	if b.keepFocus(); p.count("forceavailability") != n+1 || time.Until(b.Standing().Until) < 6*24*time.Hour {
		t.Errorf("not asked for more: %v left", time.Until(b.Standing().Until))
	}
	if !on() {
		t.Error("the longer one ended it")
	}
	there("", time.Time{})
	if on() {
		t.Error("ended on the phone, and on here")
	}
	if ok, by := paused(); ok || by != "" {
		t.Errorf("paused %v, by %q", ok, by)
	}

	// resumed by hand
	turn(end.Unix())
	if call("dnd.endSnooze"); on() {
		t.Error("the pause was ended, and focus mode is on")
	}
	// a pause that isn't its stays
	call("dnd.setSnooze", "num_minutes", "30")
	turn(0)
	if ok, by := paused(); !ok || by != "" {
		t.Errorf("a pause of its own: %v, by %q", ok, by)
	}
	call("dnd.endSnooze")

	p.set("PUT /v1/me/forceavailability/", "")
	p.mu.Lock()
	p.hook = func(_, u, _ string, _ bool) (int, string) {
		if strings.Contains(u, "forceavailability") {
			return 403, "null"
		}
		return 0, ""
	}
	p.mu.Unlock()
	if turn(end.Unix())["ok"] == true || on() {
		t.Error("Teams refused, and it is on")
	}
}

// With the option on, focus mode comes with the focus time of the calendar, which Teams tells
// of, and goes with it.
func TestFocusTime(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	now := time.Now()
	at := func(d time.Duration) string { return now.Add(d).UTC().Format("2006-01-02T15:04:05.0000000") }
	event := func(id string, from, to time.Duration, more string) string {
		return `{"id":"` + id + `","subject":"` + id + `","start":{"dateTime":"` + at(from) + `","timeZone":"UTC"},"end":{"dateTime":"` + at(to) + `","timeZone":"UTC"}` + more + `}`
	}
	p.set("/me/calendarView", `{"value":[`+strings.Join([]string{
		event("trip", -48*time.Hour, 48*time.Hour, `,"isAllDay":true,"isOrganizer":true`),
		event("theirs", -time.Hour, 10*time.Minute, `,"isOrganizer":false`),
		event("focus", -time.Minute, 2*time.Hour, `,"isOrganizer":true`),
	}, ",")+`]}`)
	there := func(availability, activity string) {
		p.set("/v1/presence/getpresence/", `[{"mri":"`+b.tenant.Self+`","presence":{"availability":"`+availability+`","activity":"`+activity+`"}}]`)
		b.readOwn(context.Background())
	}
	ends := func() int64 {
		v, _ := strconv.ParseFloat(fmt.Sprint(call("users.prefs.get")["prefs"].(map[string]any)["focus_mode_expiration_ts"]), 64)
		return int64(v)
	}
	there("DoNotDisturb", "Focusing")
	if ends() > now.Unix() {
		t.Error("nobody asked for it")
	}
	there("Available", "Available")
	call("users.prefs.set", "name", "tack_focus_calendar", "value", "true")
	there("DoNotDisturb", "Focusing")
	if got, want := ends(), now.Add(2*time.Hour).Unix(); got != want {
		t.Errorf("it ends at %d, and the event at %d", got, want)
	}
	if r := call("dnd.info"); r["snooze_enabled"] != true {
		t.Errorf("nothing is paused: %v", r)
	}
	there("DoNotDisturb", "Focusing")
	if ends() == 0 {
		t.Error("told of again, it ended")
	}
	call("users.prefs.set", "name", "focus_mode_expiration_ts", "value", "0")
	if there("DoNotDisturb", "Focusing"); ends() > 0 {
		t.Error("turned off by hand, it came back")
	}
	there("Available", "Available")
	p.set("/me/calendarView", `{"value":[]}`)
	if there("DoNotDisturb", "Focusing"); ends() != 9999999999 {
		t.Errorf("the calendar doesn't say when: %d", ends())
	}
	if there("Available", "Available"); ends() > 0 {
		t.Error("the focus time is over, and focus mode isn't")
	}
	if r := call("dnd.info"); r["snooze_enabled"] != false {
		t.Errorf("still paused: %v", r)
	}
	if n := p.count("forceavailability"); n != 0 {
		t.Errorf("Teams was told %d times what it told", n)
	}
}
