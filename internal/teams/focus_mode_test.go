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

	// nor does it end sooner for focus mode, turned on meanwhile, and ended or left to end
	ends := func() time.Duration { return time.Until(b.Standing().Until).Round(time.Minute) }
	half, long := time.Now().Add(30*time.Minute), time.Now().Add(3*time.Hour)
	for _, x := range []struct {
		name         string
		focus        time.Time
		before, then string        // the minutes of a pause there was, and of one asked for with focus mode on
		menu, phone  time.Duration // or of one chosen as a state, here or on the phone
		with, after  time.Duration
	}{
		{name: "a state chosen later", focus: half, menu: 24 * time.Hour, with: 24 * time.Hour, after: 24 * time.Hour},
		{name: "one from the phone", focus: half, phone: 24 * time.Hour, with: 24 * time.Hour, after: 24 * time.Hour},
		{name: "one cut short on the phone", focus: half, before: "1440", phone: time.Hour, with: time.Hour, after: time.Hour},
		{name: "a longer one", focus: half, before: "1440", with: 24 * time.Hour, after: 24 * time.Hour},
		{name: "a shorter one", focus: long, before: "60", with: 3 * time.Hour, after: time.Hour},
		{name: "one asked for later", focus: half, then: "120", with: 2 * time.Hour, after: 2 * time.Hour},
		{name: "none", focus: half, with: 30 * time.Minute},
	} {
		if x.before != "" {
			call("dnd.setSnooze", "num_minutes", x.before)
		}
		turn(x.focus.Unix())
		if x.then != "" {
			call("dnd.setSnooze", "num_minutes", x.then)
		}
		there("DoNotDisturb", b.Standing().Until) // as Teams has it, which isn't news
		if x.menu > 0 {
			if err := b.Stand("DoNotDisturb", time.Now().Add(x.menu)); err != nil {
				t.Fatal(err)
			}
		}
		if x.phone > 0 {
			there("DoNotDisturb", time.Now().Add(x.phone))
		}
		if got := ends(); !on() || got != x.with {
			t.Errorf("%s: with focus mode on (%v), paused for %v, want %v", x.name, on(), got, x.with)
		}
		turn(0)
		ok, by := paused()
		if got := ends(); ok != (x.after > 0) || by != "" || ok && got != x.after {
			t.Errorf("%s: afterwards, paused %v by %q, for %v, want %v", x.name, ok, by, got, x.after)
		}
		if call("dnd.endSnooze"); b.Standing().State == "DoNotDisturb" {
			t.Errorf("%s: the pause doesn't end", x.name)
		}
	}

	// one that ended on the phone, which isn't known here yet
	call("dnd.setSnooze", "num_minutes", "1440")
	n = p.count("forceavailability")
	if turn(half.Unix()); p.count("forceavailability") != n+1 {
		t.Error("turned on over a pause, it isn't asked for")
	}
	call("dnd.endSnooze")
	call("dnd.setSnooze", "num_minutes", "1440")
	b.mu.Lock()
	b.own.last = b.own.last.Add(-time.Hour)
	b.mu.Unlock()
	p.set("/v1/presence/getpresence/", `[{"mri":"`+b.tenant.Self+`","presence":{"availability":"Available","activity":"Available"}}]`)
	if turn(half.Unix()); !on() || ends() != 30*time.Minute {
		t.Errorf("a pause ended on the phone came back with focus mode (%v): %v", on(), ends())
	}
	turn(0)

	// Teams may write the end otherwise: it is still focus mode's
	turn(9999999999)
	there("DoNotDisturb", b.Standing().Until.Truncate(time.Minute))
	if turn(0); b.Standing().State == "DoNotDisturb" {
		t.Errorf("turned off, its pause goes on for %v", ends())
	}

	// more of it was refused, and it is still focus mode's
	turn(9999999999)
	two := time.Now().Add(48 * time.Hour)
	b.sess.World.FocusAsks(two)
	there("DoNotDisturb", two)
	refuse := true
	p.mu.Lock()
	p.hook = func(_, u, _ string, _ bool) (int, string) {
		if refuse && strings.Contains(u, "forceavailability") {
			return 503, "null"
		}
		return 0, ""
	}
	p.mu.Unlock()
	b.keepFocus()
	p.mu.Lock()
	refuse = false
	p.mu.Unlock()
	there("DoNotDisturb", two.Add(time.Second))
	if turn(0); b.Standing().State == "DoNotDisturb" {
		t.Errorf("turned off after a refusal, its pause goes on for %v", ends())
	}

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

	// over a pause of the viewer's, which is neither made longer nor ended
	p.set("PUT /v1/me/forceavailability/", "null")
	call("dnd.setSnooze", "num_minutes", "60")
	until := b.Standing().Until
	n := p.count("forceavailability")
	forced := `","forcedAvailability":{"availability":"DoNotDisturb","expiry":"` + until.UTC().Format(time.RFC3339) + `"},"x":"`
	if there("DoNotDisturb", "Focusing"+forced); ends() != 9999999999 {
		t.Errorf("with a pause there, it ends at %d", ends())
	}
	b.keepFocus()
	if there("DoNotDisturb", "DoNotDisturb"+forced); ends() > 0 {
		t.Error("the focus time is over, and the pause holds focus mode")
	}
	r := call("dnd.info")
	if left, _ := r["snooze_remaining"].(float64); r["snooze_enabled"] != true || left < 3000 || left > 3600 || p.count("forceavailability") != n {
		t.Errorf("the pause of an hour is %v, and Teams was asked %d times", r, p.count("forceavailability")-n)
	}

	// that pause ends before the focus time, which goes on
	there("DoNotDisturb", "Focusing"+forced)
	there("DoNotDisturb", "Focusing")
	if r := call("dnd.info"); ends() != 9999999999 || r["snooze_enabled"] != true {
		t.Errorf("in the focus time (until %d), after the pause: %v", ends(), r)
	}
	if there("Available", "Available"); ends() > 0 || call("dnd.info")["snooze_enabled"] != false {
		t.Error("the focus time is over, and not here")
	}

	// the app started again meanwhile: only what it keeps says that focus mode is on
	b.Session().FS.SetPrefs(map[string]any{"focus_mode_expiration_ts": 9999999999, "tack_focus_along": true})
	there("DoNotDisturb", "Focusing")
	if r := call("dnd.info"); ends() != 9999999999 || r["snooze_enabled"] != true {
		t.Errorf("started again in the focus time (until %d): %v", ends(), r)
	}
	if there("Available", "Available"); ends() > 0 || call("dnd.info")["snooze_enabled"] != false {
		t.Error("the focus time is over, and not here")
	}
}

// Tack starts again in the calendar's focus time, with a state chosen by hand in
// Teams: what focus mode pauses is still its own, and ends with it.
func TestFocusTimeAfterARestart(t *testing.T) {
	first, p, call := serveRemoteAs(t, true)
	inFocus := func(b *Bridge, p *fakePage) {
		p.set("PUT /v1/me/forceavailability/", "null")
		p.set("/me/calendarView", `{"value":[]}`)
		p.set("/v1/presence/getpresence/", `[{"mri":"`+b.tenant.Self+`","presence":{"availability":"DoNotDisturb","activity":"Focusing","forcedAvailability":{"availability":"Busy","expiry":"`+time.Now().Add(20*time.Hour).UTC().Format(time.RFC3339)+`"}}}]`)
		b.readOwn(t.Context())
	}
	call("users.prefs.set", "name", "tack_focus_calendar", "value", "true")
	inFocus(first, p)
	if call("dnd.info")["snooze_enabled"] != true {
		t.Fatal("the focus time didn't pause")
	}
	kept, err := first.sess.World.State(first.tenant.Self)
	if err != nil {
		t.Fatal(err)
	}
	b, p, call := serveRemoteAs(t, true)
	if err := b.sess.World.Restore(kept); err != nil {
		t.Fatal(err)
	}
	inFocus(b, p)
	inFocus(b, p)
	call("users.prefs.set", "name", "focus_mode_expiration_ts", "value", "0")
	if r := call("dnd.info"); r["snooze_enabled"] != false {
		t.Errorf("turned off by hand, it is still paused: %v", r)
	}
	if got := p.lastOf("PUT", "forceavailability"); strings.Contains(got, "DoNotDisturb") {
		t.Errorf("and Teams was asked for %s", got)
	}
}

// A pause that was to outlast the calendar's focus time is ended on the phone while
// Tack is closed: turning focus mode off doesn't ask Teams for it again.
func TestPauseEndedWhileClosed(t *testing.T) {
	look := func(b *Bridge, p *fakePage, forced string) {
		p.set("PUT /v1/me/forceavailability/", "null")
		p.set("/me/calendarView", `{"value":[]}`)
		p.set("/v1/presence/getpresence/", `[{"mri":"`+b.tenant.Self+`","presence":{"availability":"DoNotDisturb","activity":"Focusing","forcedAvailability":`+forced+`}}]`)
		b.readOwn(t.Context())
	}
	first, p, call := serveRemoteAs(t, true)
	call("users.prefs.set", "name", "tack_focus_calendar", "value", "true")
	p.set("PUT /v1/me/forceavailability/", "null")
	if r := call("dnd.setSnooze", "num_minutes", "1440"); r["ok"] != true {
		t.Fatal(r)
	}
	look(first, p, `{"availability":"DoNotDisturb","expiry":"`+first.Standing().Until.UTC().Format(time.RFC3339)+`"}`)
	under := func(b *Bridge) bool {
		at, _ := b.sess.World.Pref("tack_focus_under").(int)
		return int64(at) > time.Now().Unix()
	}
	if !under(first) {
		t.Fatal("the pause isn't kept for after the focus time")
	}
	kept, err := first.sess.World.State(first.tenant.Self)
	if err != nil {
		t.Fatal(err)
	}
	b, p, call := serveRemoteAs(t, true)
	if err := b.sess.World.Restore(kept); err != nil {
		t.Fatal(err)
	}
	look(b, p, "null")
	call("users.prefs.set", "name", "focus_mode_expiration_ts", "value", "0")
	if r := call("dnd.info"); r["snooze_enabled"] != false {
		t.Errorf("it is paused again: %v", r)
	}
	if got := p.lastOf("PUT", "forceavailability"); strings.Contains(got, "DoNotDisturb") {
		t.Errorf("and Teams was asked for %s", got)
	}
}

// The calendar's focus time, of an hour, began over a pause of a day, which is then
// ended on the phone: when the hour is over nothing is paused, whether Tack was open
// or not.
func TestPauseEndedInTheFocusTime(t *testing.T) {
	for _, closed := range []bool{false, true} {
		b, p, call := serveRemoteAs(t, true)
		look := func(activity, forced string) {
			at := func(d time.Duration) string { return time.Now().Add(d).UTC().Format("2006-01-02T15:04:05.0000000") }
			p.set("PUT /v1/me/forceavailability/", "null")
			p.set("/me/calendarView", `{"value":[{"id":"f","subject":"f","isOrganizer":true,"start":{"dateTime":"`+at(-time.Minute)+`","timeZone":"UTC"},"end":{"dateTime":"`+at(time.Hour)+`","timeZone":"UTC"}}]}`)
			p.set("/v1/presence/getpresence/", `[{"mri":"`+b.tenant.Self+`","presence":{"availability":"DoNotDisturb","activity":"`+activity+`","forcedAvailability":`+forced+`}}]`)
			b.readOwn(t.Context())
		}
		look("Available", "null")
		call("users.prefs.set", "name", "tack_focus_calendar", "value", "true")
		if r := call("dnd.setSnooze", "num_minutes", "1440"); r["ok"] != true {
			t.Fatal(r)
		}
		look("Focusing", `{"availability":"DoNotDisturb","expiry":"`+b.Standing().Until.UTC().Format(time.RFC3339)+`"}`)
		if closed {
			kept, err := b.sess.World.State(b.tenant.Self)
			if err != nil {
				t.Fatal(err)
			}
			b, p, call = serveRemoteAs(t, true)
			if err := b.sess.World.Restore(kept); err != nil {
				t.Fatal(err)
			}
		}
		b.mu.Lock()
		b.own.last = time.Time{} // the pause was asked for long ago
		b.mu.Unlock()
		look("Focusing", "null")
		if r := call("dnd.info"); r["snooze_enabled"] != true || r["snooze_remaining"].(float64) > 3700 {
			t.Errorf("closed %v: in the focus time, paused for %v s", closed, r["snooze_remaining"])
		}
	}
}

// A status that was scheduled with a pause begins in the calendar's focus time, which
// is then turned off: the pause goes on.
func TestPlannedPauseInTheFocusTime(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	p.set("PUT /v1/me/forceavailability/", "null")
	p.set("PUT /v1/me/publishnote", "null")
	p.set("/me/calendarView", `{"value":[]}`)
	look := func(forced string) {
		p.set("/v1/presence/getpresence/", `[{"mri":"`+b.tenant.Self+`","presence":{"availability":"DoNotDisturb","activity":"Focusing","forcedAvailability":`+forced+`}}]`)
		b.mu.Lock()
		b.own.last = time.Time{}
		b.mu.Unlock()
		b.readOwn(t.Context())
	}
	call("users.prefs.set", "name", "tack_focus_calendar", "value", "true")
	look("null")
	now := time.Now()
	at := func(d time.Duration) string { return strconv.FormatInt(now.Add(d).Unix(), 10) }
	if r := call("users.customStatus.schedule", "emoji", ":palm_tree:", "text", "consulta", "date_scheduled", at(time.Minute), "date_expire", at(3*time.Hour), "is_dnd", "true", "duration", "custom"); r["ok"] != true {
		t.Fatal(r)
	}
	b.sess.World.StartStatus(now.Add(2 * time.Minute))
	if got := p.lastOf("PUT", "forceavailability"); !strings.Contains(got, "DoNotDisturb") {
		t.Fatalf("Teams wasn't asked for the pause: %q", got)
	}
	look(`{"availability":"DoNotDisturb","expiry":"` + now.Add(3*time.Hour).UTC().Format(time.RFC3339) + `"}`)
	call("users.prefs.set", "name", "focus_mode_expiration_ts", "value", "0")
	if r := call("dnd.info"); r["snooze_enabled"] != true || r["snooze_remaining"].(float64) > 3*3600+60 {
		t.Errorf("turned off, the pause is %v", r)
	}
}
