package ui

import (
	"context"
	"fmt"
	"image"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/aloud"
	"github.com/some-du6e/clack/internal/ui/composer"
	"github.com/some-du6e/clack/internal/ui/shortcut"
)

// focusName is what has the focus, in a word.
func (e *perfEnv) focusName() string {
	t := e.r.Source().FocusTag()
	switch t.(type) {
	case nil:
		return "nothing"
	case *composer.Editor:
		return "message field"
	case *sbKbTag:
		return "sidebar"
	case *widget.Clickable:
		_, at, _ := e.r.Source().AreaBounds(t)
		for _, it := range aloud.Read(&e.r, e.size) {
			if it.At == at && it.Name != "" {
				name, _, _ := strings.Cut(it.Name, "\n")
				return name
			}
		}
		return fmt.Sprint("a button at ", at)
	}
	return strings.TrimPrefix(fmt.Sprintf("%T", t), "*")
}

// goKey presses k and lets the window follow.
func (e *perfEnv) goKey(k key.Name, m key.Modifiers) {
	if k == key.NameTab {
		e.tabKey(m)
	} else {
		e.press(k, m)
	}
	for range 3 {
		e.frame()
	}
}

// F6 goes through the sections of the window and each takes the focus where it was;
// Tab goes round the one it is in, with a toolbar, the tabs and a list for one stop
// each, and the arrows go through those.
func TestTackSections(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1280, 800), 1)
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	e.openChannel(ids["engenharia-geral"])
	e.settle(500 * time.Millisecond)
	at := func(sec, name string) {
		t.Helper()
		if got := e.focusName(); e.a.nav.at != sec || got != name {
			t.Errorf("the focus is at %q of %q, want %q of %q", got, e.a.nav.at, name, sec)
		}
	}
	at(secPrimary, "message field")
	first := "Voltar no histórico"
	if shortcut.GOOS != "darwin" {
		first = "Menu"
	}
	for _, s := range [][2]string{{secStrip, "Criar novo"}, {secTop, first}, {secSwitcher, "Workspaces"}, {secRail, "Início"}, {secSidebar, "sidebar"}, {secPrimary, "message field"}} {
		e.goKey(key.NameF6, 0)
		at(s[0], s[1])
	}
	e.goKey(key.NameF6, key.ModShift)
	at(secSidebar, "sidebar")
	e.goKey(key.NameF6, key.ModShift)
	at(secRail, "Início")

	// the tabs: one stop, and the arrows end at their ends
	e.goKey(key.NameUpArrow, 0)
	at(secRail, "Início")
	e.goKey(key.NameDownArrow, 0)
	e.goKey(key.NameDownArrow, 0)
	third := e.focusName()
	e.goKey(key.NameEnd, 0)
	at(secRail, "Mais")
	e.goKey(key.NameDownArrow, 0)
	at(secRail, "Mais")
	e.goKey(key.NameHome, 0)
	at(secRail, "Início")
	e.goKey(key.NameDownArrow, 0)
	e.goKey(key.NameDownArrow, 0)
	if third == "Início" || e.focusName() != third {
		t.Errorf("down twice is %q, and then %q", third, e.focusName())
	}
	e.goKey(key.NameTab, 0)
	at(secRail, third) // it is the only stop there
	e.goKey(key.NameF6, 0)
	at(secSidebar, "sidebar")
	e.goKey(key.NameF6, key.ModShift)
	at(secRail, third) // where it was

	// the sidebar: the filter, the list for one, the edge, and round
	e.goKey(key.NameF6, 0)
	var got []string
	for range 12 {
		e.goKey(key.NameTab, 0)
		if e.a.nav.at != secSidebar {
			t.Fatalf("Tab left the sidebar for %q", e.a.nav.at)
		}
		got = append(got, e.focusName())
		if e.focusName() == "sidebar" {
			break
		}
	}
	if len(got) > 8 || got[len(got)-1] != "sidebar" {
		t.Errorf("the sidebar's stops: %q", got)
	}

	// the conversation: after the field its tools, before it the formatting
	e.goKey(key.NameF6, 0)
	at(secPrimary, "message field")
	e.goKey(key.NameTab, key.ModShift)
	at(secPrimary, "Negrito")
	e.goKey(key.NameRightArrow, 0)
	at(secPrimary, "Itálico")
	e.goKey(key.NameTab, 0)
	at(secPrimary, "message field")
	e.goKey(key.NameTab, 0)
	at(secPrimary, "Anexar")
	e.goKey(key.NameTab, key.ModShift)
	e.goKey(key.NameTab, key.ModShift)
	at(secPrimary, "Itálico")

	// a message: what is in it, and then its toolbar
	e.goKey(key.NameTab, key.ModShift)
	at(secPrimary, "messages.kbNav")
	e.goKey(key.NameUpArrow, 0)
	e.goKey(key.NameUpArrow, 0)
	e.goKey(key.NameUpArrow, 0)
	got = nil
	for range 20 {
		e.goKey(key.NameTab, 0)
		if got = append(got, e.focusName()); got[len(got)-1] == "Negrito" || got[len(got)-1] == "Itálico" {
			break
		}
	}
	if all := strings.Join(got, ", "); !strings.Contains(all, "3 respostas") || !strings.Contains(all, "Mais ações") {
		t.Errorf("a message's stops: %s", all)
	}
	t.Logf("a message's stops: %q", got)

	// round and round: it says how to leave
	for i := 0; i < 200 && !e.a.overlayOpen(); i++ {
		e.goKey(key.NameTab, 0)
	}
	if !e.a.overlayOpen() {
		t.Error("nothing says how to go to another section")
	}
}

// toSection goes to sec with F6.
func (e *perfEnv) toSection(t *testing.T, sec string) {
	t.Helper()
	for range len(sectionOrder) + 1 {
		if e.goKey(key.NameF6, 0); e.a.nav.at == sec {
			return
		}
	}
	t.Fatalf("F6 never gets to %q", sec)
}

// tabRound is what Tab goes through from where the focus is until it is there again.
func (e *perfEnv) tabRound(t *testing.T) (tags []event.Tag, names []string) {
	t.Helper()
	e.a.nav.told = true
	sec, from := e.a.nav.at, e.r.Source().FocusTag()
	for range 80 {
		e.goKey(key.NameTab, 0)
		f := e.r.Source().FocusTag()
		if tags, names = append(tags, f), append(names, e.focusName()); f == from {
			return tags, names
		}
		if e.a.nav.at != sec {
			t.Errorf("Tab left %q for %q, at %q", sec, e.a.nav.at, e.focusName())
			return tags, names
		}
	}
	t.Errorf("Tab doesn't come back to where it was in %q: %q", sec, names)
	return tags, names
}

// What is over a list, or beside it, is in Tab's way: only what its rows have isn't.
func TestTackTabGetsThere(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1440, 900), 1)
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	ch := ids["engenharia-geral"]
	e.openChannel(ch)
	e.settle(500 * time.Millisecond)
	round := func(what string, want ...any) {
		t.Helper()
		tags, names := e.tabRound(t)
		for _, w := range want {
			if name, ok := w.(string); ok && !slices.Contains(names, name) || !ok && !slices.Contains(tags, event.Tag(w)) {
				t.Errorf("%s: Tab doesn't get to %v: %q", what, w, names)
			}
		}
	}
	msgs := e.a.data.core.S.Timeline(ch).Msgs
	root := msgs[slices.IndexFunc(msgs, func(m slack.Message) bool { return m.ReplyCount > 0 })].TS

	e.toSection(t, secSidebar)
	round("the sidebar", "sidebar", &e.a.sidebar.rz.drag)

	// a thread beside: its field is a row of its list
	e.a.OpenThread(ch, root)
	e.settle(700 * time.Millisecond)
	reply := e.a.convos[ch+"/"+root].comp.(composerBox).FocusTag()
	e.toSection(t, secPrimary)
	e.a.nav.last = nil // opened from the keyboard, it was at the list
	e.toSection(t, secSecondary)
	if e.r.Source().FocusTag() != event.Tag(reply) {
		t.Errorf("F6 to the thread gets to %q", e.focusName())
	}
	round("the thread", reply, "Negrito", "Anexar", "Mais ações", "Fechar", "messages.kbNav", "Ana Modelo", &e.a.secondary.rz.drag)
	e.goKey(key.NameTab, key.ModShift) // and back
	e.goKey(key.NameTab, 0)
	if e.r.Source().FocusTag() != event.Tag(reply) {
		t.Errorf("one back and one on, the focus is at %q", e.focusName())
	}
	e.typeText("x")
	e.settle(200 * time.Millisecond)
	if in, beside := e.a.convos[ch+"/"+root].comp.(composerBox).DocText(), e.channelComposer(ch).DocText(); in != "x" || beside != "" {
		t.Errorf("a letter for the thread: the thread's field has %q, the channel's %q", in, beside)
	}
	e.a.CloseSecondary()

	// beside the conversation
	e.a.OpenSplit("c/" + ids["deploys"])
	e.settle(700 * time.Millisecond)
	e.toSection(t, secSplit)
	round("the split view", "message field", "messages.kbNav", "Fechar", &e.a.split.rz.drag)
	e.a.CloseSplit()
	e.settle(300 * time.Millisecond)

	// over the messages: the days, and what is unread
	if _, err := e.a.data.core.MarkUnread(context.Background(), ch, msgs[1].TS); err != nil {
		t.Fatal(err)
	}
	e.settle(2 * time.Second)
	e.toSection(t, secPrimary)
	round("the conversation", "message field", "Marcar como lida", "messages.kbNav")
	_, names := e.tabRound(t)
	now, last := time.Now(), -1
	for _, m := range msgs { // the days in the order they are read, whatever the time is now
		sec, err := strconv.ParseFloat(m.TS, 64)
		if err != nil {
			t.Fatal(err)
		}
		day := i18n.DayDivider("pt-BR", time.Unix(int64(sec), 0), now, false)
		at := slices.Index(names, day)
		if at < last || at < 0 {
			t.Errorf("the day %q is at %d, the one before it at %d: %q", day, at, last, names)
		}
		last = at
	}

	// past the last message, the field again
	for i := 0; e.focusName() != "messages.kbNav"; i++ {
		if i > 20 {
			t.Fatal("no list")
		}
		e.goKey(key.NameTab, key.ModShift)
	}
	for i := 0; i < 20 && e.focusName() == "messages.kbNav"; i++ {
		e.goKey(key.NameDownArrow, 0)
	}
	if e.focusName() != "message field" {
		t.Errorf("past the last message, the focus is at %q", e.focusName())
	}

	// a page's own list is the sidebar
	e.a.Navigate("dms")
	e.settle(900 * time.Millisecond)
	e.toSection(t, secSidebar)
	round("the DMs' list", "views.vkList", &e.a.sbWide.rz.drag)

	// a toast over a page of rows
	e.a.Navigate("threads")
	e.settle(900 * time.Millisecond)
	e.a.ToastUndo("Canal silenciado", func() {})
	e.a.toast.until = time.Now().Add(time.Minute)
	e.frame()
	e.toSection(t, secPrimary)
	round("a toast", e.a.toast.btn)
}

// In a narrow window the pane at the side is over the conversation, whose field isn't
// somewhere to go to.
func TestTackTabUnderThePane(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(533, 600), 1)
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	ch := ids["engenharia-geral"]
	e.openChannel(ch)
	e.settle(500 * time.Millisecond)
	mine := e.channelComposer(ch).FocusTag()
	e.a.OpenProfile(image.Point{}, e.a.Core().Self().ID)
	e.settle(900 * time.Millisecond)
	for range 2 * len(sectionOrder) {
		e.goKey(key.NameF6, 0)
		if f := e.r.Source().FocusTag(); f == event.Tag(mine) {
			if _, shown, _ := e.r.Source().AreaBounds(f); shown.Min.X >= e.a.secondaryOrigin.X {
				t.Fatalf("F6 to %q gives the focus to the field under the pane, %v", e.a.nav.at, shown)
			}
		}
	}
}

// What comes up over the pane at the side is there to go to: what is under it isn't.
func TestTackTabOverThePane(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1440, 900), 1)
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	e.openChannel(ids["engenharia-geral"])
	e.settle(500 * time.Millisecond)
	e.a.OpenProfile(image.Point{}, e.a.Core().Self().ID)
	e.settle(900 * time.Millisecond)
	dir := t.TempDir()
	if err := e.a.data.core.Downloads().Keep(core.DownloadRequest{ID: "FTOAST", File: richtext.File{ID: "FTOAST", Name: "relatorio.pdf"},
		Dir: func(context.Context) (string, error) { return dir, nil }}, []byte("x")); err != nil {
		t.Fatal(err)
	}
	e.frame()
	e.frame()
	pane, _, _ := e.r.Source().AreaBounds(&e.a.nav.inSecondary)
	over := map[event.Tag]bool{}
	for _, tag := range e.r.Source().AppendFocusOrder(nil) {
		if at, _, _ := e.r.Source().AreaBounds(tag); !at.Empty() && at.In(pane) && !e.r.Source().Within(tag, &e.a.nav.inSecondary) {
			over[tag] = true
		}
	}
	if len(over) < 3 {
		t.Fatalf("%d things are over the pane", len(over))
	}
	// at once: it goes by itself before a slow machine is round
	gtx := layout.Context{Ops: new(op.Ops), Source: e.r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(e.size)}
	for _, s := range e.a.tabStops(gtx) {
		delete(over, s.tag)
	}
	for tag := range over {
		at, _, _ := e.r.Source().AreaBounds(tag)
		t.Errorf("no key gets to the %T at %v", tag, at)
	}
}

// With no room for the conversation at all, what is beside it is still there to go to.
func TestTackTabNoRoom(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(533, 400), 1)
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	e.openChannel(ids["engenharia-geral"])
	e.settle(500 * time.Millisecond)
	e.a.OpenProfile(image.Point{}, e.a.Core().Self().ID)
	e.a.OpenSplit("c/" + ids["deploys"])
	e.settle(1200 * time.Millisecond)
	var got []string
	for range sectionOrder {
		e.goKey(key.NameF6, 0)
		got = append(got, e.a.nav.at)
		if _, shown, _ := e.r.Source().AreaBounds(e.r.Source().FocusTag()); shown.Empty() {
			t.Errorf("F6 to %q gives the focus to what doesn't show, %q", e.a.nav.at, e.focusName())
		}
	}
	for _, want := range []string{secStrip, secTop, secSwitcher, secRail, secSidebar, secSplit} {
		if !slices.Contains(got, want) {
			t.Errorf("F6 never gets to %q: %q", want, got)
		}
	}
}

// The simplified layout has no rail: what is where it would be is the conversation's.
func TestTackTabSimplified(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(853, 533), 1)
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	e.a.startBBM("")
	e.openChannel(ids["engenharia-geral"])
	e.settle(900 * time.Millisecond)
	e.toSection(t, secPrimary)
	_, names := e.tabRound(t)
	for _, want := range []string{"message field", "Negrito", "Anexar", "messages.kbNav"} {
		if !slices.Contains(names, want) {
			t.Errorf("Tab doesn't get to %q: %q", want, names)
		}
	}
}

// pixels is how many of the window's pixels differ from was.
func (e *perfEnv) pixels(t *testing.T, was *image.RGBA) (*image.RGBA, int) {
	t.Helper()
	img := image.NewRGBA(image.Rectangle{Max: e.size})
	if err := e.gpu.Screenshot(img); err != nil {
		t.Fatal(err)
	}
	n := 0
	for i := 0; was != nil && i < len(img.Pix); i += 4 {
		for k := range 3 {
			if d := int(img.Pix[i+k]) - int(was.Pix[i+k]); d > 12 || d < -12 {
				n++
				break
			}
		}
	}
	return img, n
}

// Wherever Tab gets to on a page, something shows that the focus is there.
func TestTackFocusIsSeen(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1280, 800), 1)
	if e.gpu == nil {
		t.Skip("no GPU")
	}
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	for _, page := range []string{"c/" + ids["engenharia-geral"], "dms", "activity", "threads", "unreads", "later", "files", "directories", "huddles", "calendar", "search?q=deploy"} {
		e.a.Navigate(page)
		e.a.nav.told = true
		e.settle(900 * time.Millisecond)
		seen := map[event.Tag]bool{}
		for range 70 {
			for range 10 { // there isn't always one
				if e.a.nav.at == secPrimary && len(seen) > 0 {
					break
				}
				e.goKey(key.NameF6, 0)
				if e.a.nav.at == secPrimary {
					break
				}
			}
			f := e.r.Source().FocusTag()
			if f == nil || seen[f] {
				break
			}
			seen[f] = true
			if _, ok := f.(*composer.Editor); !ok { // a caret blinks
				name := e.focusName()
				with, _ := e.pixels(t, nil)
				e.r.Source().Execute(key.FocusCmd{})
				e.a.notePress()
				e.frame()
				if _, edge := f.(*gesture.Drag); edge {
					e.settle(400 * time.Millisecond) // it goes out slowly
				}
				e.frame()
				_, n := e.pixels(t, with)
				e.r.Source().Execute(key.FocusCmd{Tag: f})
				e.a.kbMode, e.a.kbShows = true, true
				e.frame()
				e.frame()
				if n < 20 {
					_, at, _ := e.r.Source().AreaBounds(f)
					t.Errorf("%s: nothing shows that the focus is at %q, %v", page, name, at)
				}
			}
			e.goKey(key.NameTab, 0)
		}
		t.Logf("%s: %d stops", page, len(seen))
	}
}

// A menu opened with the keyboard gives the focus back to its button, which shows it.
func TestTackMenuGivesFocusBack(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1280, 800), 1)
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	e.openChannel(ids["engenharia-geral"])
	e.settle(500 * time.Millisecond)
	e.goKey(key.NameTab, key.ModShift)
	e.goKey(key.NameTab, key.ModShift) // the messages, and then the toolbar of one
	for _, name := range []string{"Mais ações", "Notificações", "Criar novo"} {
		if name == "Criar novo" {
			e.goKey(key.NameF6, 0)
		}
		for i := 0; i < 40 && e.focusName() != name; i++ {
			e.goKey(key.NameTab, 0)
		}
		if e.focusName() != name {
			t.Fatalf("Tab never gets to %q", name)
		}
		e.press(key.NameReturn, 0)
		e.settle(300 * time.Millisecond)
		if !e.a.overlayOpen() {
			t.Fatalf("Enter on %q opens nothing", name)
		}
		e.press(key.NameEscape, 0)
		e.settle(300 * time.Millisecond)
		if e.a.overlayOpen() || e.focusName() != name || !e.a.ringDone {
			t.Errorf("after the menu of %q the focus is at %q, and shows: %v", name, e.focusName(), e.a.ringDone)
		}
	}
}
