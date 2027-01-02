package ui

import (
	"encoding/json"
	"fmt"
	"image"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/aloud"
)

// A huddle other people are in, in a group of Teams: its line in the conversation with
// the way in, and the row in the sidebar; over, neither has it.
func TestTackHuddleUnderway(t *testing.T) {
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(1440, 900), 1)
	ch := ids["vendas-geral"]
	who := ""
	for _, u := range e.a.Core().S.Users {
		if u.RealName == "Ana Modelo" || u.Profile.RealName == "Ana Modelo" {
			who = u.ID
		}
	}
	if ch == "" || who == "" {
		t.Fatal("nobody to begin it")
	}
	e.openChannel(ch)
	start := time.Now().Add(-4 * time.Minute)
	room := map[string]any{"id": "RLIVE", "channels": []string{ch}, "date_start": start.Unix(), "created_by": who, "participants": []string{who},
		"participant_history": []string{who}, "has_ended": false, "call_family": "huddle", "name": ""}
	tell := func(kind string) {
		s.World.Push(map[string]any{"type": kind, "user": who, "room": room, "huddle": room})
		raw, _ := json.Marshal(room)
		s.World.Place(ch, slack.Message{Type: "message", Subtype: "huddle_thread", TS: fmt.Sprintf("%d.000100", start.Unix()), User: "USLACKBOT", Text: "Um huddle aconteceu", Room: raw})
	}
	s.World.Underway(ch, room)
	tell("sh_room_join")
	e.until("the window knows it", 10*time.Second, func() bool { e.frame(); _, on := e.a.huddles().Live(ch); return on })
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	e.settle(2 * time.Second)
	e.drawnFrame()
	says := func(what string) bool {
		return slices.ContainsFunc(aloud.Read(&e.r, e.size), func(it aloud.Item) bool { return strings.Contains(it.Name, what) })
	}
	for _, what := range []string{"Há um huddle acontecendo. Ana Modelo já está no huddle.", "Entrar no huddle"} {
		if !says(what) {
			t.Errorf("it goes on, and the window doesn't say %q", what)
		}
	}
	if dir := os.Getenv("TACK_SHOT"); dir != "" {
		e.shotTo(t, dir, "underway.png")
	}
	room["participants"], room["has_ended"], room["date_end"] = []string{}, true, time.Now().Unix()
	s.World.Underway(ch, nil)
	tell("sh_room_leave")
	e.until("the window knows it is over", 10*time.Second, func() bool { e.frame(); _, on := e.a.huddles().Live(ch); return !on })
	e.settle(2 * time.Second)
	e.drawnFrame()
	if says("Entrar no huddle") || !says("Um huddle aconteceu.") {
		t.Error("it is over, and the window has the way in")
	}
	if dir := os.Getenv("TACK_SHOT"); dir != "" {
		e.shotTo(t, dir, "over.png")
	}
}
