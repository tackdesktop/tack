package teams

import (
	"context"
	"strings"
	"testing"
	"time"
)

func lastBody(p *fakePage, part string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := len(p.asked) - 1; i >= 0; i-- {
		if strings.Contains(p.asked[i], part) {
			return p.sent[i]
		}
	}
	return ""
}

// bodies are all that was sent to an address with part in it.
func bodies(p *fakePage, part string) (all []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, u := range p.asked {
		if strings.Contains(u, part) {
			all = append(all, p.sent[i])
		}
	}
	return all
}

func ownPresence(more string) string {
	return `[{"mri":"8:orgid:me","presence":{"availability":"Available","activity":"Available"` + more + `}}]`
}

func TestStanding(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	p.set("PUT /v1/me/forceavailability/", "null")
	p.set("PUT /v1/me/workLocation/", "null")
	manual := func() bool { return call("users.getPresence")["manual_away"] == true }
	paused := func() bool { return call("dnd.info")["snooze_enabled"] == true }
	for _, c := range []struct {
		state        string
		away, paused bool
		more         string
	}{
		{"Busy", false, false, ""}, {"BeRightBack", true, false, ""}, {"Offline", true, false, `"activity":"OffWork"`},
		{"DoNotDisturb", false, true, ""}, {"Available", false, false, ""}, {"Away", true, false, ""},
	} {
		if err := b.Stand(c.state, time.Time{}); err != nil {
			t.Fatal(err)
		}
		body := lastBody(p, "forceavailability")
		// always with an end: one without would stay after its reason went
		if !strings.Contains(body, `"availability":"`+c.state+`"`) || !strings.Contains(body, "desiredExpirationTime") || !strings.Contains(body, c.more) {
			t.Errorf("%s: %s", c.state, body)
		}
		if manual() != c.away || paused() != c.paused {
			t.Errorf("%s: away %v, paused %v", c.state, manual(), paused())
		}
	}
	if err := b.Stand("", time.Time{}); err != nil || manual() || paused() {
		t.Errorf("back to Teams: %v, away %v", err, manual())
	}
	if b.Stand("Sleeping", time.Time{}) == nil || b.WorkFrom("moon") == nil {
		t.Error("something Teams doesn't have was sent")
	}
	if err := b.WorkFrom("remote"); err != nil || !strings.Contains(lastBody(p, "workLocation"), `"location":2`) || b.Standing().Place != "remote" {
		t.Errorf("work location: %v, %s", err, lastBody(p, "workLocation"))
	}
}

// A pause gives back what it covered.
func TestPauseCovers(t *testing.T) {
	b, p, _ := serveRemoteAs(t, true)
	p.set("PUT /v1/me/forceavailability/", "null")
	_ = b.Stand("Busy", time.Time{})
	_ = b.Snooze(time.Now().Add(time.Hour))
	if s := b.Standing(); s.State != "DoNotDisturb" {
		t.Errorf("paused: %+v", s)
	}
	_ = b.Snooze(time.Time{})
	if s := b.Standing(); s.State != "Busy" {
		t.Errorf("after: %+v", s)
	}
}

// What was chosen in Teams itself, or before the app started, is the
// viewer's here too.
func TestStandingFromElsewhere(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	end := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	p.set("POST /presence/getpresence/", ownPresence(`,"forcedAvailability":{"availability":"DoNotDisturb","expiry":"`+end+`"},"workLocation":{"location":"Office"}`))
	b.readOwn(context.Background())
	if s := b.Standing(); s.State != "DoNotDisturb" || s.Place != "office" || call("dnd.info")["snooze_enabled"] != true {
		t.Errorf("%+v, %v", s, call("dnd.info"))
	}
	p.set("POST /presence/getpresence/", ownPresence(""))
	b.readOwn(context.Background())
	if s := b.Standing(); s.State != "" || call("dnd.info")["snooze_enabled"] == true {
		t.Errorf("after: %+v", s)
	}
}

func TestPresenceShown(t *testing.T) {
	for in, want := range map[string]string{"Available": "active ", "Busy": "active Ocupado", "BeRightBack": "away Volto logo", "Away": "away ", "Offline": "away ", "": "away ", "PresenceUnknown": "away "} {
		p, text, _ := presenceOf(in)
		if p+" "+text != want {
			t.Errorf("%q: %s %s", in, p, text)
		}
	}
	b, _, _ := serveRemote(t)
	b.setNote("x", presence{Out: true})
	if text, icon := b.noteOf("x"); text != "Fora do escritório" || icon != ":no_entry:" { // a palm tree is a holiday
		t.Errorf("out of office: %q %s", text, icon)
	}
	b.setNote("x", presence{Out: true, Note: "volto dia 5"})
	if text, _ := b.noteOf("x"); text != "Fora do escritório" {
		t.Errorf("with a message: %q", text)
	}
	if out, reply := b.awayOf("x"); !out || reply != "volto dia 5" {
		t.Errorf("what they wrote: %v, %q", out, reply)
	}
}
