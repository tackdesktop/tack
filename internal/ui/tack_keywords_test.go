package ui

import (
	"image"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/aloud"
)

// A word the viewer wrote in Preferences calls them in a channel of Teams: the number
// in the sidebar, which stays when the numbers are read again, and the Activity page.
func TestTackKeywords(t *testing.T) {
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(1440, 900), 1)
	e.openChannel(ids["engenharia-geral"])
	done := make(chan error, 1)
	e.a.setNotifyPrefs(map[string]any{"global_keywords": "frete, nota fiscal"}, func(err error) { done <- err })
	e.until("the keywords kept", 10*time.Second, func() bool { e.frame(); return len(done) > 0 })
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	ch := ids["vendas-geral"]
	who := ""
	for _, u := range e.a.Core().S.Users {
		if u.RealName == "Ana Modelo" || u.Profile.RealName == "Ana Modelo" {
			who = u.ID
		}
	}
	if who == "" {
		t.Fatal("nobody to write it")
	}
	ment := func() int { c, _ := e.a.Core().S.Count(ch); return c.MentionCount }
	before := ment()
	s.World.Receive(ch, slack.Message{User: who, Text: "O valor do Frete mudou na planilha"})
	e.until("the channel counts it", 10*time.Second, func() bool { e.frame(); return ment() == before+1 })
	cl, err := s.NewClient()
	if err != nil {
		t.Fatal(err)
	}
	again, err := cl.Counts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	e.a.Core().S.SetCounts(again)
	if got := ment(); got != before+1 {
		t.Errorf("once the numbers are read again, the channel has %d, want %d", got, before+1)
	}
	e.a.Navigate("activity")
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	e.settle(2 * time.Second)
	e.drawnFrame()
	row := ""
	for _, it := range aloud.Read(&e.r, e.size) {
		if strings.Contains(it.Name, "valor do Frete") {
			row = it.Name
		}
	}
	if !strings.HasPrefix(row, "Ana Modelo") || !strings.Contains(row, "Menção em #vendas-geral") {
		t.Errorf("in Activity it is %q", row)
	}
}
