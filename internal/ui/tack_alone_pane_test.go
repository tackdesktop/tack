package ui

import (
	"image"
	"os"
	"testing"
	"time"

	"gioui.org/io/key"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/fakeslack"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/aloud"
	"github.com/some-du6e/clack/internal/ui/composer"
)

// With a profile in the conversation's place, what is picked in the page's own list shows.
func TestTackListUnderAlonePane(t *testing.T) {
	e, _, _ := tackWindow(t, "pt-BR", image.Pt(1050, 700), 1)
	a := e.a
	for _, page := range []string{"dms", "activity"} {
		a.Navigate(page)
		e.settle(1200 * time.Millisecond)
		e.click(image.Pt(194, 230))
		e.settle(600 * time.Millisecond)
		a.navSrc = srcPrimary
		a.OpenUserProfile(demo.SelfID)
		e.settle(600 * time.Millisecond)
		if !a.secondary.alone {
			t.Fatalf("%s: the profile is beside the conversation", page)
		}
		e.click(image.Pt(194, 310))
		e.settle(900 * time.Millisecond)
		if a.secondary.open() {
			t.Errorf("%s: another row was pressed, and the profile is over what it shows", page)
		}
		e.shotTo(t, os.Getenv("TACK_SHOTS"), "alone-"+page)
	}
}

// Escape leaves a profile that has the conversation's place: what is under it isn't read until
// it shows.
func TestTackEscapeUnderAlonePane(t *testing.T) {
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(900, 640), 1)
	a, ch := e.a, ids["engenharia-geral"]
	e.openChannel(ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	e.toLatest()
	e.settle(800 * time.Millisecond)
	a.OpenUserProfile(demo.SelfID)
	e.settle(500 * time.Millisecond)
	other := ""
	for _, u := range s.WS.Users {
		if u.ID != demo.SelfID && !u.IsBot {
			other = u.ID
		}
	}
	n := s.FS.CallCount("conversations.mark")
	s.World.Receive(ch, slack.Message{User: other, Text: "chegou agora"})
	e.settle(1200 * time.Millisecond)
	if got := s.FS.CallCount("conversations.mark") - n; got != 0 {
		t.Errorf("the conversation was read %d times with the profile over it", got)
	}
	e.press(key.NameEscape, 0)
	if a.secondary.open() {
		t.Error("the profile is still there")
	}
}

// A change refused in a window of its own is there again, and not in the main window.
func TestTackEditRefusedInOwnWindow(t *testing.T) {
	t.Run("there", func(t *testing.T) { editRefusedInOwnWindow(t, false) })
	t.Run("gone", func(t *testing.T) { editRefusedInOwnWindow(t, true) })
}

// gone: the window is at another conversation when it is refused, and is closed by its button.
func editRefusedInOwnWindow(t *testing.T, gone bool) {
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(1280, 800), 1)
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	a, ch := e.a, ids["engenharia-geral"]
	s.World.Receive(ch, slack.Message{User: demo.SelfID, Text: "uma minha"})
	e.openChannel(ch)
	e.settle(600 * time.Millisecond)
	e.toLatest()
	o := takeWindows(t, e, image.Pt(960, 720))
	a.OpenInWindow("c/" + ch)
	o.both("its field", 5*time.Second, func() bool {
		if o.w == nil {
			return false
		}
		c := o.w.face.pane.convos[ch+"/"]
		return c != nil && c.comp != nil
	})
	o.both("", 500*time.Millisecond, nil)
	o.press("Mensagem engenharia-geral")
	o.both("", 200*time.Millisecond, nil)
	o.stroke(key.NameUpArrow, 0)
	edit := func(w *ownWindow) (c *composer.Composer) {
		a.inWindow(w, func() {
			c = a.convos[ch+"/"].list.(interface{ EditComposer() *composer.Composer }).EditComposer()
		})
		return c
	}
	o.both("the edit", 5*time.Second, func() bool { return edit(o.w) != nil })
	o.both("", 300*time.Millisecond, nil)
	o.own.Queue(key.EditEvent{Text: " mudada"})
	o.both("", 300*time.Millisecond, nil)
	f := fakeslack.Fault{Error: "restricted_action", Times: 1}
	if gone {
		f.Delay = time.Second
	}
	s.FS.SetFault("chat.update", f)
	o.stroke(key.NameReturn, 0)
	if gone {
		o.both("", 200*time.Millisecond, nil)
		a.inWindow(o.w, func() { a.Navigate("c/" + ids["deploys"]) })
		o.both("it was refused", 5*time.Second, func() bool { return composer.AnyEditLeft() })
		o.both("", 300*time.Millisecond, nil)
		if edit(nil) != nil {
			t.Error("it is in the main window, with its own there")
		}
		a.ownGone(o.w) // what DestroyEvent does
		e.until("it in the main window", 5*time.Second, func() bool { return edit(nil) != nil })
		return
	}
	o.both("it came back", 5*time.Second, func() bool { return len(o.w.face.overlays) == 1 && edit(o.w) != nil })
	o.stroke(key.NameReturn, 0)
	o.both("the keyboard in it", 5*time.Second, func() bool { c := edit(o.w); return c != nil && c.Focused() })
	if edit(nil) != nil {
		t.Error("it is in the main window too")
	}
}
