package ui

import (
	"fmt"
	"image"
	"os"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/semantic"
	"gioui.org/widget"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/ui/aloud"
	"github.com/some-du6e/clack/internal/ui/composer"
	"github.com/some-du6e/clack/internal/ui/popups"
	"github.com/some-du6e/clack/internal/ui/tabstops"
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
	note := func() {
		t.Helper()
		c, ok := e.r.Source().FocusTag().(*widget.Clickable)
		if !ok || seen[c] {
			return
		}
		seen[c] = true
		at, _, _ := e.r.Source().AreaBounds(c)
		if !e.a.ringDone {
			t.Errorf("the button at %v has no ring", at)
		}
		if dir != "" && len(seen)%8 == 1 {
			e.shotTo(t, dir, fmt.Sprintf("ring%03d", len(seen)))
		}
	}
	for range 6 { // the sections, all that Tab gets to in each, and along every bar
		first := e.r.Source().FocusTag()
		for i := 0; i < 60; i++ {
			e.tabKey(0)
			at := e.r.Source().FocusTag()
			note()
			for range 20 {
				was := e.r.Source().FocusTag()
				if tabstops.BarOf(was) == nil {
					break
				}
				e.goKey(key.NameRightArrow, 0)
				if note(); e.r.Source().FocusTag() == was {
					break
				}
			}
			if at == first || e.a.overlayOpen() {
				break
			}
		}
		e.goKey(key.NameF6, 0)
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

// A box that is ticked has the ring itself, and not the line of its label, on every page
// of Preferences.
func TestTackFocusOnBoxes(t *testing.T) {
	e, _, _ := tackWindow(t, "pt-BR", image.Pt(1440, 900), 1)
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	dir := os.Getenv("TACK_RESIZER_SHOTS")
	p := &prefsModal{a: e.a}
	boxes := 0
	lines := map[string]int{}
	for _, tab := range p.pages() {
		e.a.openPrefsSection(tab.id)
		e.settle(400 * time.Millisecond)
		seen := map[event.Tag]bool{}
		for i := 0; i < 80; i++ {
			e.tabKey(0)
			c, ok := e.r.Source().FocusTag().(*widget.Clickable)
			if ok && seen[c] {
				break
			}
			if seen[c] = true; !ok {
				continue
			}
			at, shown, _ := e.r.Source().AreaBounds(c)
			for _, it := range aloud.Read(&e.r, e.size) {
				if (it.Kind != aloud.Check && it.Kind != aloud.Choice) || shown.Empty() || !it.At.Overlaps(shown) || it.At.Dx() > at.Dx()+2 || it.At.Dy() > at.Dy()+2 {
					continue
				}
				if at.Dx() > 60 {
					lines[tab.id]++
				}
				if boxes++; at.Dx() > 60 && !e.a.ringAt.Empty() {
					t.Errorf("%s: the ring of %q is its line's, %v", tab.id, it.Name, at)
					e.shotTo(t, dir, fmt.Sprintf("box-%s-%d", tab.id, i))
				}
				break
			}
		}
	}
	if boxes < 20 {
		t.Errorf("Tab got to %d boxes", boxes)
	}
	t.Logf("%d boxes, with a line: %v", boxes, lines)
}

// In the dialogs as well, each of which draws its own.
func TestTackFocusOnBoxesOfDialogs(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1440, 900), 1)
	a, ch := e.a, ids["engenharia-geral"]
	e.openChannel(ch)
	e.settle(500 * time.Millisecond)
	dir := os.Getenv("TACK_RESIZER_SHOTS")
	for _, d := range []struct {
		name  string
		open  func()
		boxes int
	}{
		{"new channel", func() { e.channelToSee() }, 1},
		{"notifications", func() { a.ShowOverlay(popups.NewChannelNotifyModal(a, ch)) }, 2},
		{"huddle to come", func() { a.ShowOverlay(popups.NewHuddleScheduleModal(a, ch)) }, 1},
	} {
		d.open()
		e.settle(500 * time.Millisecond)
		boxes, seen := 0, map[event.Tag]bool{}
		for i := range 30 {
			e.tabKey(0)
			c := e.r.Source().FocusTag()
			if seen[c] {
				break
			}
			seen[c] = true
			box, ok := e.r.Source().BoxIn(c)
			if line, _, _ := e.r.Source().AreaBounds(c); !ok || line.Dx() < 2*box.At.Dx() {
				continue
			}
			if boxes++; a.ringAt != box.At {
				t.Errorf("%s: the ring of stop %d is at %v, its box at %v", d.name, i, a.ringAt, box.At)
			}
			if boxes == 1 {
				e.shotTo(t, dir, "boxes-"+d.name)
			}
		}
		if boxes < d.boxes {
			t.Errorf("%s: Tab got to %d boxes, want %d", d.name, boxes, d.boxes)
		}
		e.key(key.NameEscape, 0)
		e.settle(300 * time.Millisecond)
	}
}

// channelToSee opens the dialog of a new channel where it asks who sees it.
func (e *perfEnv) channelToSee() {
	e.a.OpenCreateChannel()
	e.frame()
	m, _ := topOverlay[*popups.CreateChannelModal](e.a)
	m.SetName("novo-canal")
	e.until("the name is fine", 10*time.Second, m.CanNext)
	for range 2 {
		if m.Next(); m.Step() == "visibility" {
			break
		}
		e.frame()
	}
	e.until("who sees it", 5*time.Second, func() bool { return m.Step() == "visibility" })
	e.settle(300 * time.Millisecond)
}

// What is open over the window has Tab to itself, whoever draws it: it doesn't get to the
// buttons under it.
func TestTackTabStaysInWhatIsOver(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1440, 900), 1)
	a, ch := e.a, ids["engenharia-geral"]
	e.openChannel(ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	for _, d := range []struct {
		name string
		open func()
		most int // of stops; 0: it has none
	}{
		{"details", func() { a.OpenDetailsTab(ch, "settings") }, 20},
		{"members", func() { a.OpenDetailsTab(ch, "members") }, 30},
		{"preferences", func() { a.openPrefsSection("mark_as_read") }, 30},
		{"bell", func() { a.openNotifPrefs(ch) }, 10},
		{"profile card", func() { a.OpenProfileCard(image.Pt(600, 300), demo.SelfID) }, 15},
	} {
		d.open()
		e.settle(600 * time.Millisecond)
		l := a.overlayLayers[a.overlays[len(a.overlays)-1]]
		if l == nil {
			t.Errorf("%s: nothing is open", d.name)
			continue
		}
		for _, mods := range []key.Modifiers{0, key.ModShift} {
			var first event.Tag
			n := 0
			for range d.most + 1 {
				e.tabKey(mods)
				to := e.r.Source().FocusTag()
				if to == nil || !e.r.Source().Within(to, &l.area) {
					t.Errorf("%s: Tab number %d, %v, goes to %s, under it", d.name, n+1, mods, e.focusName())
					break
				}
				if full, _, _ := e.r.Source().AreaBounds(to); full.Dx() >= e.size.X-2 {
					t.Errorf("%s: a stop is the whole window, %s", d.name, e.focusName())
				}
				if to == first {
					break
				}
				if n++; first == nil {
					first = to
				}
				if n == 2 && mods == 0 {
					e.shotTo(t, os.Getenv("TACK_RESIZER_SHOTS"), "over-"+d.name)
				}
			}
			if n > d.most {
				t.Errorf("%s: %d stops, and it isn't round yet", d.name, n)
			}
			t.Logf("%s: %d stops", d.name, n)
		}
		e.key(key.NameEscape, 0)
		e.settle(300 * time.Millisecond)
	}
}

// Of some radio buttons Tab gets to the one that is on, and the arrows go through them and
// choose, round from the last one to the first: a browser's.
func TestTackRadioKeys(t *testing.T) {
	e, _, _ := tackWindow(t, "pt-BR", image.Pt(1440, 900), 1)
	a := e.a
	e.channelToSee()
	on := func() string { // the one that has the focus, and that it is chosen
		b, ok := e.r.Source().BoxIn(e.r.Source().FocusTag())
		if !ok || !b.On {
			return fmt.Sprintf("%s, chosen: %v", e.focusName(), b.On)
		}
		name, _, _ := strings.Cut(e.focusName(), ",")
		return name
	}
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	for range 6 {
		if e.tabKey(0); e.r.Source().FocusTag() != nil {
			if b, ok := e.r.Source().BoxIn(e.r.Source().FocusTag()); ok && b.Class == semantic.RadioButton {
				break
			}
		}
	}
	e.frame()
	first := on()
	e.press(key.NameDownArrow, 0)
	e.frame()
	e.frame()
	second := on()
	if first == second || strings.Contains(first+second, "chosen") {
		t.Errorf("the arrow goes from %q to %q", first, second)
	}
	e.press(key.NameDownArrow, 0)
	e.frame()
	e.frame()
	if got := on(); got != first {
		t.Errorf("down from the last one is %q, want %q", got, first)
	}
	e.press(key.NameUpArrow, 0)
	e.frame()
	e.frame()
	if got := on(); got != second {
		t.Errorf("up from the first one is %q, want %q", got, second)
	}
	e.tabKey(0)
	if b, ok := e.r.Source().BoxIn(e.r.Source().FocusTag()); ok {
		t.Errorf("Tab goes to another of them, %+v", b)
	}

	// and on a page of the Preferences
	e.key(key.NameEscape, 0)
	e.settle(300 * time.Millisecond)
	a.openPrefsSection("mark_as_read")
	e.settle(400 * time.Millisecond)
	radios, seen := 0, map[event.Tag]bool{}
	for range 40 {
		e.tabKey(0)
		c := e.r.Source().FocusTag()
		if seen[c] {
			break
		}
		seen[c] = true
		if b, ok := e.r.Source().BoxIn(c); ok && b.Class == semantic.RadioButton {
			if radios++; !b.On {
				t.Errorf("Tab gets to one that isn't on, %s", e.focusName())
			}
		}
	}
	if radios != 1 {
		t.Errorf("%d stops among the radio buttons, want 1", radios)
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

// Tab leaves the field where there is nothing to pick, whatever the text looks like, and
// takes the row where there is.
func TestTackTabWithNothingToPick(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1440, 900), 1)
	ch := ids["engenharia-geral"]
	e.openChannel(ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	c := e.channelComposer(ch)
	in := func() bool { return e.r.Source().Focused(c.FocusTag()) }
	for _, tc := range []struct {
		text  string
		picks bool
	}{{"corrigido no PR #4512", false}, {"falei com @fornecedor hoje de manha", false}, {"tudo certo", false}, {"oi @bru", true}} {
		e.until("the field has the focus", 10*time.Second, func() bool { e.frame(); return in() })
		e.typeText(tc.text)
		e.settle(500 * time.Millisecond)
		if c.PopupOpen() != tc.picks {
			t.Fatalf("%q: suggestions open: %v", tc.text, c.PopupOpen())
		}
		e.goKey(key.NameTab, 0)
		if in() != tc.picks {
			t.Errorf("%q: after Tab in the field: %v", tc.text, in())
		}
		if !in() {
			e.goKey(key.NameTab, key.ModShift)
			if !in() {
				t.Errorf("%q: Shift+Tab doesn't come back to the field", tc.text)
			}
			e.goKey(key.NameTab, key.ModShift)
			if in() {
				t.Errorf("%q: Shift+Tab stays in the field", tc.text)
			}
			e.goKey(key.NameTab, 0)
		}
		e.press("A", key.ModShortcut)
		e.press(key.NameDeleteBackward, 0)
		e.frame()
	}
}

// A draft edited on its page lets Tab go as well.
func TestTackTabLeavesADraft(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1440, 900), 1)
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	ch := ids["engenharia-geral"]
	e.openChannel(ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	e.typeText("um rascunho de teste")
	e.settle(1500 * time.Millisecond)
	e.openChannel(ids["deploys"])
	e.settle(time.Second)
	e.a.Navigate("drafts")
	e.settle(time.Second)
	var at image.Rectangle
	for y := 130; y < 500 && at.Empty(); y += 20 {
		e.move(f32.Pt(900, float32(y)))
		e.settle(100 * time.Millisecond)
		for _, it := range aloud.Read(&e.r, e.size) {
			if strings.Contains(it.Name, "Editar rascunho") && it.Kind == aloud.Button {
				at = it.At
			}
		}
	}
	if at.Empty() {
		t.Fatal("no draft to edit")
	}
	e.click(at.Min.Add(at.Size().Div(2)))
	e.settle(500 * time.Millisecond)
	editor := func() bool { _, ok := e.r.Source().FocusTag().(*composer.Editor); return ok }
	for i := 0; i < 60 && !editor(); i++ {
		e.goKey(key.NameTab, 0)
	}
	if !editor() {
		t.Fatal("Tab doesn't get to the draft's text")
	}
	for _, m := range []key.Modifiers{0, key.ModShift} {
		e.goKey(key.NameTab, m)
		if editor() {
			t.Errorf("Tab stays in the draft (%v)", m)
		}
		e.goKey(key.NameTab, m^key.ModShift)
		if !editor() {
			t.Errorf("Tab doesn't come back to the draft (%v), but to %q", m, e.focusName())
		}
	}
}
