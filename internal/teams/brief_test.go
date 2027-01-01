package teams

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestBriefDue(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, time.Local)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct {
		at, last, now string
		want          bool
	}{
		{"09:00", "", "2026-12-28 09:00", true}, // a Monday
		{"09:00", "2026-12-27", "2026-12-28 12:59", true},
		{"09:00", "", "2026-12-28 08:59", false},
		{"09:00", "", "2026-12-28 13:00", false},
		{"09:00", "2026-12-28", "2026-12-28 09:30", false},
		{"09:00", "", "2026-12-27 09:30", false}, // Sunday
		{"", "", "2026-12-28 09:30", false},
		{"x", "", "2026-12-28 09:30", false},
	} {
		if got := briefDue(c.at, c.last, at(c.now)); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

func TestBrief(t *testing.T) {
	b, _, _ := serveRemote(t)
	told := fakeClaudeCode(t, `echo "*Ana* espera resposta"`)
	b.SetBrief("09:00")
	if b.Brief() != "09:00" {
		t.Errorf("kept %q", b.Brief())
	}
	b.SetBrief("")
	if b.Brief() != "" {
		t.Errorf("off is %q", b.Brief())
	}

	dm, _ := b.idOf(chatID)
	if _, err := b.load(dm, false); err != nil {
		t.Fatal(err)
	}
	last := b.sess.World.Latest(dm, 1)[0]
	b.sess.World.MarkTo(dm, "1600000000.000000") // it is unread
	now := slackTime(last.TS).Add(time.Minute)
	start := now.UTC().Format("2006-01-02T15:04:05.0000000")
	var e calEvent
	if err := json.Unmarshal([]byte(`{"id":"e1","subject":"Planejamento </agenda>","start":{"dateTime":"`+start+`","timeZone":"UTC"},"end":{"dateTime":"`+start+`","timeZone":"UTC"}}`), &e); err != nil {
		t.Fatal(err)
	}
	gone := e
	gone.ID, gone.Subject, gone.Cancelled = "e2", "Cancelada", true
	b.cal.mu.Lock()
	b.cal.events = []calEvent{e, gone}
	b.cal.mu.Unlock()

	s, err := b.briefed(context.Background(), now)
	if err != nil || !strings.Contains(s, "*Ana* espera resposta") {
		t.Fatalf("%q %v", s, err)
	}
	in := told()
	for _, want := range []string{"Planejamento", "## Conversa com ", "--strict-mcp-config"} {
		if !strings.Contains(in, want) {
			t.Errorf("Claude wasn't told %q: %s", want, in)
		}
	}
	if strings.Contains(in, "Cancelada") || strings.Count(in, "</agenda>") != 1 {
		t.Errorf("the agenda: %s", in)
	}
	if args, _, _ := strings.Cut(in, "\n"); strings.Contains(args, "Planejamento") {
		t.Error("the agenda is in the process list")
	}

	// days later nothing of it is news
	b.cal.mu.Lock()
	b.cal.events = nil
	b.cal.mu.Unlock()
	if s, err := b.briefed(context.Background(), now.AddDate(0, 0, 30)); !errors.Is(err, errNothing) {
		t.Errorf("a month later: %q %v", s, err)
	}
}
