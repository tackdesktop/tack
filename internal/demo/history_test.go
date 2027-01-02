package demo

import (
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/slack"
)

// History comes by pages, the newest first, whole while messages change in their places
// (the race detector says so).
func TestHistoryPages(t *testing.T) {
	w, _ := condWorld(t)
	at := time.Date(2026, 12, 21, 12, 0, 0, 0, time.Local)
	ts := func(i int) string {
		return strconv.FormatInt(at.Add(time.Duration(i)*time.Minute).Unix(), 10) + ".000000"
	}
	for i := range 60 {
		w.Place("C1", slack.Message{TS: ts(i), User: "UANA", Text: strconv.Itoa(i)})
	}
	over := make(chan bool)
	go func() {
		defer close(over)
		for i := range 200 {
			w.Place("C1", slack.Message{TS: ts(i % 60), User: "UANA", Text: strconv.Itoa(i%60) + " " + strings.Repeat("x", i%7)})
		}
	}()
	for done := false; !done; {
		select {
		case <-over:
			done = true
		default:
		}
		next, n := "", 59
		for range 3 {
			p := w.history(url.Values{"channel": {"C1"}, "limit": {"20"}, "cursor": {next}}).(map[string]any)
			for _, m := range p["messages"].([]slack.Message) {
				if got, _, _ := strings.Cut(m.Text, " "); got != strconv.Itoa(n) {
					t.Fatalf("%q where %d goes", m.Text, n)
				}
				n--
			}
			next = p["response_metadata"].(map[string]any)["next_cursor"].(string)
		}
		if n != -1 || next == "" {
			t.Fatalf("down to %d, then %q", n, next)
		}
	}
	p := w.history(url.Values{"channel": {"C1"}, "latest": {"1.000000"}}).(map[string]any)
	if m, ok := p["messages"].([]slack.Message); !ok || m == nil || len(m) != 0 || p["has_more"] != false {
		t.Errorf("before all of them: %+v", p)
	}
}
