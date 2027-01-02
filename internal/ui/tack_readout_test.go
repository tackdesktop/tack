package ui

import (
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/ui/aloud"
)

// What comes is read where it shows: in the conversation, in the thread beside it or
// beside another page. And each message's buttons are known as its own.
func TestReadOutWhereItShows(t *testing.T) {
	said := make(chan string, 64)
	aloud.Voice = func(s string) { said <- s }
	t.Cleanup(func() { aloud.Voice = nil })
	size := image.Pt(1440, 900)
	e := newTradingPlaces(t, size)
	e.bring(1)
	side := e.sides[1]
	c := side.chans()[slices.IndexFunc(side.chans(), func(id string) bool { c, _ := side.core.Conv(id); return c.Kind == "channel" })]
	e.openChannel(c)
	e.settle(time.Second)
	e.a.focused = true
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	who := side.fs.UserIDs()[3]
	root, ev := side.fs.PostQuiet(c, who, "a raiz")
	side.fs.Push(ev)
	heard := func(when, text string, want bool) {
		t.Helper()
		e.settle(time.Second)
		got := false
		for len(said) > 0 {
			got = strings.HasSuffix(<-said, ": "+text) || got
		}
		if got != want {
			t.Errorf("%s: said %v, want %v", when, got, want)
		}
	}
	reply := func(text string) { side.fs.PushReplyLive(c, root, who, text, false) }
	heard("a message of the conversation", "a raiz", true)
	reply("fechada")
	heard("a reply, its thread closed", "fechada", false)
	e.a.OpenThread(c, root)
	e.settle(time.Second)
	reply("ao lado")
	heard("a reply, its thread open", "ao lado", true)
	e.a.Navigate("activity")
	e.settle(time.Second)
	e.a.OpenThread(c, root)
	e.settle(time.Second)
	reply("na atividade")
	heard("a reply, its thread open beside Activity", "na atividade", true)
	_, ev = side.fs.PostQuiet(c, who, "no canal")
	side.fs.Push(ev)
	heard("a message of a conversation that isn't there", "no canal", false)

	e.openChannel(c)
	if !side.fs.ReactLive(c, root, "tada", who, true) {
		t.Fatal("no message to react to")
	}
	e.settle(time.Second)
	e.drawnFrame()
	rows, buttons := 0, 0
	all := accessItems(&e.r, size)
	for _, it := range all {
		if it.Key == root {
			rows++
		}
		if it.In == root {
			buttons++
		}
	}
	if rows == 0 || buttons < 3 { // who wrote it, when, and the reaction
		t.Errorf("the message is there %d times, with %d buttons: %+v", rows, buttons, all)
	}
}
