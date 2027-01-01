package ui

import (
	"context"
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/slack"
)

// An answer in a thread the viewer follows notifies, once, written as the other messages are.
// It doesn't where they turned that off, muted the channel or paused notifications, and one in
// a thread of others doesn't either.
func TestTackAnswerInAFollowedThread(t *testing.T) {
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(1100, 700), 1)
	c := e.a.Core()
	e.until("the socket", 20*time.Second, func() bool { return c.RTM != nil && c.RTM.Connected() })
	rec := &timedNotes{}
	e.a.notify, e.a.focused = rec, false
	ch, ana, bruno := ids["engenharia-geral"], "", ""
	for _, u := range s.WS.Users {
		switch u.RealName {
		case "Ana Modelo":
			ana = u.ID
		case "Bruno Amostra":
			bruno = u.ID
		}
	}
	if ana == "" || bruno == "" {
		t.Fatal("no people")
	}
	mine := s.World.Receive(ch, slack.Message{User: demo.SelfID, Text: "Subo agora?"})
	theirs := s.World.Receive(ch, slack.Message{User: bruno, Text: "Outra conversa"})
	told := func(word string) (out []string) {
		rec.mu.Lock()
		defer rec.mu.Unlock()
		for _, n := range rec.notes {
			if strings.Contains(n.Body, word) {
				out = append(out, n.Title+" | "+n.Body)
			}
		}
		return out
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	pref := func(on bool) {
		if err := c.SetGlobalNotifyPref(ctx, "threads_everything", on); err != nil {
			t.Fatal(err)
		}
	}
	for _, x := range []struct {
		name, root, text string
		before, after    func()
		want             []string
	}{
		{name: "theirs", root: theirs, text: "palavra1"},
		{name: "off", root: mine, text: "palavra2", before: func() { pref(false) }, after: func() { pref(true) }},
		{name: "muted", root: mine, text: "palavra3", before: func() { s.World.SetMuted(ch, true) }, after: func() { s.World.SetMuted(ch, false) }},
		{name: "paused", root: mine, text: "palavra4", before: func() { s.World.Stand(false, time.Now().Add(time.Hour)) }, after: func() { s.World.Stand(false, time.Time{}) }},
		{name: "a mention", root: mine, text: "palavra5 <@" + demo.SelfID + ">", want: []string{"Nova mensagem em #engenharia-geral | Ana Modelo: palavra5 @Alex Exemplo"}},
		{name: "mine", root: mine, text: "palavra6, <@" + bruno + "> :thumbsup:", want: []string{"Nova mensagem em #engenharia-geral | Ana Modelo: palavra6, @Bruno Amostra 👍"}},
	} {
		if x.before != nil {
			x.before()
			e.untilSoft(time.Second, func() bool { return false }) // the window hears of it
		}
		s.World.Receive(ch, slack.Message{User: ana, ThreadTS: x.root, Text: x.text})
		word := x.text[:8]
		e.untilSoft(map[bool]time.Duration{true: 10 * time.Second, false: 1500 * time.Millisecond}[len(x.want) > 0], func() bool { return len(told(word)) > 0 })
		e.untilSoft(300*time.Millisecond, func() bool { return false })
		if got := told(word); !slices.Equal(got, x.want) {
			t.Errorf("%s: %q, want %q", x.name, got, x.want)
		}
		if x.after != nil {
			x.after()
			e.untilSoft(time.Second, func() bool { return false })
		}
	}
}
