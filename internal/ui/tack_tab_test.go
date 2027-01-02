package ui

import (
	"fmt"
	"image"
	"os"
	"strings"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/widget"
)

// tabKey is Tab as the window has it: what nobody takes moves the focus.
func (e *perfEnv) tabKey(mods key.Modifiers) {
	e.r.WakeupTime() // the window has read it after the frame: what is left is the press's
	e.r.Queue(input.SystemEvent{Event: key.Event{Name: key.NameTab, Modifiers: mods, State: key.Press}})
	if _, taken := e.r.WakeupTime(); !taken {
		dir := key.FocusForward
		if mods == key.ModShift {
			dir = key.FocusBackward
		}
		e.r.MoveFocus(dir)
	}
	e.frame()
	e.frame()
}

// Whatever button Tab gets to shows that it has the focus, and a press takes it away.
func TestTackFocusShows(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1440, 900), 1)
	ch := ids["engenharia-geral"]
	e.openChannel(ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	e.settle(500 * time.Millisecond)
	dir := os.Getenv("TACK_RESIZER_SHOTS")
	seen := map[*widget.Clickable]bool{}
	for i := range 300 {
		e.tabKey(0)
		c, ok := e.r.Source().FocusTag().(*widget.Clickable)
		if !ok {
			continue
		}
		if seen[c] {
			break
		}
		seen[c] = true
		at, _, _ := e.r.Source().AreaBounds(c)
		if !e.a.ringDone {
			t.Errorf("the button at %v has no ring", at)
		}
		if dir != "" && i%8 == 0 {
			e.shotTo(t, dir, fmt.Sprintf("ring%03d", i))
		}
	}
	if len(seen) < 25 {
		t.Errorf("Tab got to %d buttons", len(seen))
	}
	e.click(image.Pt(700, 300))
	e.frame()
	if e.a.ringDone {
		t.Error("the ring stays after a press")
	}

	// in a dialog it is the dialog's buttons that have it, over everything
	e.a.openPrefs()
	e.settle(500 * time.Millisecond)
	clear(seen)
	for i := range 40 {
		e.tabKey(0)
		c, ok := e.r.Source().FocusTag().(*widget.Clickable)
		if !ok || seen[c] {
			continue
		}
		seen[c] = true
		if at, _, _ := e.r.Source().AreaBounds(c); !e.a.ringDone {
			t.Errorf("in the dialog the button at %v has no ring", at)
		}
		for range 3 {
			e.frame()
		}
		if _, at, _ := e.r.Source().AreaBounds(c); at != e.a.ringAt && e.a.ringAt != (image.Rectangle{}) {
			t.Errorf("the ring is at %v and the button at %v", e.a.ringAt, at)
		}
		if dir != "" && len(seen)%4 == 1 {
			e.shotTo(t, dir, fmt.Sprintf("prefs%03d", i))
		}
	}
	if len(seen) < 10 {
		t.Errorf("Tab got to %d buttons in the dialog", len(seen))
	}
}

// Tab in the message field goes on to the buttons, and back with Shift, as in Slack. It
// stays the menu's of people while that is open, a list's at the start of an item, and a
// tab in code.
func TestTackTabLeavesTheField(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1440, 900), 1)
	ch := ids["engenharia-geral"]
	e.openChannel(ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	c := e.channelComposer(ch)
	in := func() bool { return e.r.Source().Focused(c.FocusTag()) }
	e.until("the field has the focus", 10*time.Second, func() bool { e.frame(); return in() })
	e.typeText("oi")
	e.frame()
	e.tabKey(0)
	if in() {
		t.Fatal("Tab stays in the field")
	}
	if dir := os.Getenv("TACK_RESIZER_SHOTS"); dir != "" {
		e.shotTo(t, dir, "tab")
	}
	e.tabKey(key.ModShift)
	if !in() {
		t.Fatal("Shift+Tab doesn't go back to it")
	}
	if got := c.DocText(); got != "oi" {
		t.Errorf("it has %q", got)
	}
	e.typeText(" @ana")
	e.until("the menu of people", 10*time.Second, func() bool {
		return strings.Contains(strings.Join(e.drawnFrame(), "|"), "Ana Modelo")
	})
	e.tabKey(0)
	if got := c.DocText(); !in() || !strings.Contains(got, "Ana Modelo") {
		t.Errorf("Tab in the menu: in the field %v, which has %q", in(), got)
	}
}
