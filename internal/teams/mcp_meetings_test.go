package teams

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestAgentReadsTheCalendar(t *testing.T) {
	b, p, _ := serveRemote(t)
	at := time.Date(2026, 3, 10, 13, 0, 0, 0, time.UTC)
	p.set("graph.microsoft.com/v1.0/me/calendarView?", `{"value":[{"subject":"Planejamento","start":{"dateTime":"2026-03-10T13:00:00.0000000"},"end":{"dateTime":"2026-03-10T14:00:00.0000000"},
		"organizer":{"emailAddress":{"name":"Ana Modelo"}},"responseStatus":{"response":"accepted"},"attendees":[{"emailAddress":{"name":"Bruno Amostra"},"status":{"response":"declined"}}]}]}`)
	ask := func(args string) string {
		s, err := b.tool("list_meetings", json.RawMessage(args))
		if err != nil {
			s = err.Error()
		}
		return s
	}
	got := ask(`{"date":"2026-03-10","days":2}`)
	for _, want := range []string{at.Local().Format("2006-01-02 15:04"), "Planejamento", "convite de Ana Modelo", "Bruno Amostra (não vai)"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %q", want, got)
		}
	}
	if got := ask(`{"date":"amanhã"}`); !strings.Contains(got, "AAAA-MM-DD") {
		t.Error(got)
	}
}
