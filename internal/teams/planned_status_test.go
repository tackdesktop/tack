package teams

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

// A status to be set later is kept here, as Teams has none, and set when its
// time comes: once, and only when Teams takes it.
func TestPlannedStatus(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	w := b.Session().World
	now := time.Now()
	at := func(d time.Duration) string { return strconv.FormatInt(now.Add(d).Unix(), 10) }
	plan := func(text string, from, to time.Duration, more ...string) map[string]any {
		t.Helper()
		return call("users.customStatus.schedule", append([]string{"emoji", ":palm_tree:", "text", text, "date_scheduled", at(from), "date_expire", at(to), "is_dnd", "false", "duration", "custom"}, more...)...)
	}
	list := func() (out []string) {
		t.Helper()
		ss, _ := call("users.customStatus.list")["statuses"].([]any)
		for _, s := range ss {
			out = append(out, s.(map[string]any)["text"].(string))
		}
		return out
	}
	self := func() string {
		prof, _ := call("users.profile.get")["profile"].(map[string]any)
		s, _ := prof["status_text"].(string)
		return s
	}
	late := plan("congresso", 48*time.Hour, 72*time.Hour)
	if late["ok"] != true {
		t.Fatalf("planned: %v", late)
	}
	if r := plan("férias", time.Hour, 2*time.Hour); r["ok"] != true {
		t.Fatalf("planned: %v", r)
	}
	if r := plan("ao contrário", 2*time.Hour, time.Hour); r["ok"] != false {
		t.Error("one that ends before it starts was kept")
	}
	if got := strings.Join(list(), ","); got != "férias,congresso" {
		t.Errorf("by start: %s", got)
	}
	if got := w.NextStatus(); got.Unix() != now.Add(time.Hour).Unix() {
		t.Errorf("next: %v", got)
	}
	// it survives the app closing
	raw, err := w.State("")
	if err != nil || w.Restore(raw) != nil || len(list()) != 2 {
		t.Errorf("after a restart: %v %v", list(), err)
	}

	w.StartStatus(now)
	if self() != "" || len(list()) != 2 {
		t.Errorf("before its time: %q %v", self(), list())
	}
	w.StartStatus(now.Add(61 * time.Minute)) // Teams refuses it
	if self() != "" || len(list()) != 2 {
		t.Errorf("after a refusal: %q %v", self(), list())
	}
	p.set("PUT /v1/me/publishnote", "null")
	p.set("PUT /v1/me/forceavailability/", "null")
	before := p.count("publishnote")
	w.StartStatus(now.Add(61 * time.Minute))
	w.StartStatus(now.Add(62 * time.Minute))
	if self() != "férias" || len(list()) != 1 || p.count("publishnote") != before+1 {
		t.Errorf("at its time: %q %v, asked %d times", self(), list(), p.count("publishnote")-before)
	}

	// edited, then out with the pause; one that ended meanwhile is forgotten
	p.set("/v1/presence/getpresence/", `[]`)
	id := late["scheduled_status"].(map[string]any)["id"].(string)
	if r := plan("viagem", 24*time.Hour, 72*time.Hour, "custom_status_id", id, "is_dnd", "true"); r["ok"] != true {
		t.Fatalf("edited: %v", r)
	}
	plan("curta", 5*time.Hour, 6*time.Hour)
	w.StartStatus(now.Add(25 * time.Hour))
	if r := call("dnd.info"); self() != "viagem" || len(list()) != 0 || r["snooze_enabled"] != true {
		t.Errorf("after a night asleep: %q %v %v", self(), list(), r)
	}

	r := plan("apagada", time.Hour, 2*time.Hour)
	call("users.customStatus.deleteScheduled", "custom_status_id", r["scheduled_status"].(map[string]any)["id"].(string))
	if len(list()) != 0 || !w.NextStatus().IsZero() {
		t.Errorf("deleted: %v", list())
	}
}

// What the viewer chose since is theirs, here or in another of Teams' apps.
func TestPlannedStatusGivesWay(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	w := b.Session().World
	now := time.Now()
	plan := func(text string, from, to time.Duration, dnd string) {
		t.Helper()
		at := func(d time.Duration) string { return strconv.FormatInt(now.Add(d).Unix(), 10) }
		if r := call("users.customStatus.schedule", "emoji", ":palm_tree:", "text", text, "date_scheduled", at(from), "date_expire", at(to), "is_dnd", dnd); r["ok"] != true {
			t.Fatalf("%s: %v", text, r)
		}
	}
	self := func() string {
		prof, _ := call("users.profile.get")["profile"].(map[string]any)
		s, _ := prof["status_text"].(string)
		return s
	}
	left := func() int { ss, _ := call("users.customStatus.list")["statuses"].([]any); return len(ss) }
	hand := func(text string) {
		t.Helper()
		if r := call("users.profile.set", "profile", `{"status_text":"`+text+`","status_emoji":":fire:","status_expiration":0}`); r["ok"] != true {
			t.Fatalf("by hand: %v", r)
		}
	}
	noted := func(at time.Time) {
		p.set("/v1/presence/getpresence/", `[{"mri":"`+b.tenant.Self+`","presence":{"availability":"Available","activity":"Available","note":{"message":"do celular","publishTime":"`+at.UTC().Format(time.RFC3339)+`","expiry":"9999-12-31T00:00:00Z"}}}]`)
	}

	// refused, and then they set one here
	plan("férias", -time.Minute, 48*time.Hour, "false")
	if _, refused := w.StartStatus(now); refused != "" || left() != 1 {
		t.Errorf("the first refusal: %q, %d left", refused, left())
	}
	p.set("PUT /v1/me/publishnote", "null")
	p.set("PUT /v1/me/forceavailability/", "null")
	hand("plantão")
	w.StartStatus(now.Add(time.Hour))
	if self() != "plantão" || left() != 0 {
		t.Errorf("over what they chose: %q, %d left", self(), left())
	}

	// late, with one set on the phone after its time; and with one from before
	noted(now.Add(2 * time.Hour))
	plan("viagem", time.Hour, 48*time.Hour, "false")
	if w.StartStatus(now.Add(3 * time.Hour)); self() != "plantão" || left() != 0 {
		t.Errorf("over the phone's: %q, %d left", self(), left())
	}
	noted(now)
	plan("viagem", time.Hour, 48*time.Hour, "false")
	if w.StartStatus(now.Add(3 * time.Hour)); self() != "viagem" {
		t.Errorf("late: %q", self())
	}

	// of several, the last that isn't over
	plan("quinzena", 24*time.Hour, 15*24*time.Hour, "false")
	plan("médico", 72*time.Hour, 73*time.Hour, "false")
	if w.StartStatus(now.Add(5 * 24 * time.Hour)); self() != "quinzena" || left() != 0 {
		t.Errorf("five days later: %q, %d left", self(), left())
	}

	// a longer pause isn't cut short
	call("dnd.setSnooze", "num_minutes", strconv.Itoa(3*24*60))
	plan("foco", time.Hour, 2*time.Hour, "true")
	w.StartStatus(now.Add(61 * time.Minute))
	if s, _ := call("dnd.info")["snooze_remaining"].(float64); self() != "foco" || s < 48*3600 {
		t.Errorf("%q: %v s of the pause left", self(), s)
	}
}

// One Teams doesn't take is tried ever more rarely, and said once; a pause it
// didn't take is tried again without the status; and one deleted while Teams
// answers doesn't stay there.
func TestPlannedStatusTrouble(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	w := b.Session().World
	now := time.Now()
	plan := func(dnd string) string {
		t.Helper()
		r := call("users.customStatus.schedule", "emoji", ":palm_tree:", "text", "férias", "date_scheduled", strconv.FormatInt(now.Add(time.Hour).Unix(), 10), "date_expire", strconv.FormatInt(now.Add(900*time.Hour).Unix(), 10), "is_dnd", dnd)
		s, _ := r["scheduled_status"].(map[string]any)
		id, _ := s["id"].(string)
		return id
	}
	answer := map[string]int{"publishnote": 400, "forceavailability": 400}
	during := func() {}
	p.mu.Lock()
	p.hook = func(_, u, _ string, _ bool) (int, string) {
		for part, status := range answer {
			if strings.Contains(u, part) {
				during()
				return status, "null"
			}
		}
		return 0, ""
	}
	p.mu.Unlock()
	p.set("/v1/presence/getpresence/", `[]`)
	plan("true")
	told := 0
	for i := range 900 { // an hour of Follow
		if _, refused := w.StartStatus(now.Add(time.Hour + time.Duration(i)*4*time.Second)); refused == "férias" {
			told++
		}
	}
	if n := p.count("publishnote"); n < 5 || n > 12 || told != 1 {
		t.Errorf("asked %d times in an hour, and said so %d times", n, told)
	}

	answer["publishnote"] = 200
	before := p.count("publishnote")
	w.StartStatus(now.Add(3 * time.Hour)) // and the pause isn't taken
	if ss, _ := call("users.customStatus.list")["statuses"].([]any); len(ss) != 0 || call("dnd.info")["snooze_enabled"] != false {
		t.Errorf("set, it is listed still: %v", ss)
	}
	answer["forceavailability"] = 200
	w.StartStatus(now.Add(4 * time.Hour))
	if call("dnd.info")["snooze_enabled"] != true || p.count("publishnote") != before+1 {
		t.Errorf("the pause was lost, or the status set %d times", p.count("publishnote")-before)
	}

	call("users.profile.set", "profile", `{"status_text":"","status_emoji":"","status_expiration":0}`)
	id := plan("false")
	once := true
	during = func() {
		if once {
			once = false
			call("users.customStatus.deleteScheduled", "custom_status_id", id)
		}
	}
	w.StartStatus(now.Add(61 * time.Minute))
	prof, _ := call("users.profile.get")["profile"].(map[string]any)
	p.mu.Lock()
	last := p.sent[len(p.sent)-1]
	p.mu.Unlock()
	if s, _ := prof["status_text"].(string); s != "" || !strings.Contains(last, `"message":""`) {
		t.Errorf("deleted meanwhile, it stayed: %q, %s", s, last)
	}
}
