package ui

import (
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/io/key"

	"github.com/some-du6e/clack/internal/i18n"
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
	_, ev = side.fs.PostQuiet(c, who, "para todos") // sent to the channel too
	ev["thread_ts"], ev["subtype"] = root, "thread_broadcast"
	side.fs.Push(ev)
	heard("a reply for the channel too, its thread open beside Activity", "para todos", true)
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
	all := e.a.accessItems(&e.r, size)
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

	// whatever is in it: what a terminal writes, pasted
	for _, text := range []string{"\x1b", "\x1b[31merro no build\x1b[0m"} {
		ts, ev := side.fs.PostQuiet(c, who, text)
		side.fs.Push(ev)
		e.until("the message", 10*time.Second, func() bool { e.frame(); return side.core.S.Holds(c, ts, "") })
		e.settle(time.Second)
		e.drawnFrame()
		all := e.a.accessItems(&e.r, size) // the first has nothing to read, and did away with the app
		i := slices.IndexFunc(all, func(it app.AccessItem) bool { return it.Key == ts })
		if len(text) > 1 && (i < 0 || !strings.Contains(all[i].Name, "erro no build")) {
			t.Errorf("the message %q isn't read", text)
		}
	}

	// the field one of the viewer's is changed in has a name
	_, ev = side.fs.PostQuiet(c, side.core.Self().ID, "a minha")
	side.fs.Push(ev)
	e.settle(time.Second)
	e.a.kbRelated = kbRelNav
	e.a.focusList(e.a.convos[c+"/"])
	e.settle(400 * time.Millisecond)
	e.press(key.NameReturn, 0)
	e.settle(600 * time.Millisecond)
	e.drawnFrame()
	all = e.a.accessItems(&e.r, size)
	if i := slices.IndexFunc(all, func(it app.AccessItem) bool { return it.Role == app.AccessField && it.Focused }); i < 0 || all[i].Name != i18n.L("Edit message") || all[i].Value != "a minha" {
		t.Errorf("changing a message, the field in use isn't called so: %+v", all)
	}
}
