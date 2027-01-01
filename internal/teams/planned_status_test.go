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
