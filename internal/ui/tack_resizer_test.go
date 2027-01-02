package ui

import (
	"image"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/io/key"

	"github.com/some-du6e/clack/internal/ui/aloud"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// The columns go wider and narrower with the keyboard, as the page of shortcuts says: Tab
// gets to the edge of each, the arrows move it, and the sidebar closes and opens with them.
func TestTackResizeWithKeys(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1440, 900), 1)
	ch := ids["engenharia-geral"]
	e.openChannel(ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	tab := func(r *colResizer) {
		t.Helper()
		for range 400 {
			e.r.MoveFocus(key.FocusForward)
			e.frame()
			if e.r.Source().Focused(&r.drag) {
				e.frame()
				return
			}
		}
		t.Fatal("Tab doesn't get there")
	}
	press := func(names ...key.Name) {
		for _, n := range names {
			e.press(n, 0)
			e.frame()
		}
	}
	s := &e.a.sidebar
	tab(&s.rz)
	if s.rz.lit != 1 {
		t.Errorf("with the focus it is lit %v", s.rz.lit)
	}
	was := s.width
	press(key.NameRightArrow)
	if s.width != was+10 || s.mode != "manual" {
		t.Fatalf("a step to the right: %d %q, from %d", s.width, s.mode, was)
	}
	press(key.NameLeftArrow, key.NameDownArrow, key.NameDownArrow, key.NameUpArrow)
	if s.width != was-10 {
		t.Errorf("one back, two down and one up: %d, from %d", s.width, was)
	}
	if e.a.prefsPath() != "" && (e.a.prefs.SidebarW != s.intent || e.a.prefs.SidebarWMode != "manual") {
		t.Errorf("kept as %d %q, want %d", e.a.prefs.SidebarW, e.a.prefs.SidebarWMode, s.intent)
	}
	for range 60 {
		press(key.NameRightArrow)
	}
	if s.width != sbWidthMax || s.hidden {
		t.Errorf("to the end: %d, hidden %v", s.width, s.hidden)
	}
	for range 40 {
		if press(key.NameLeftArrow); s.hidden {
			break
		}
	}
	if !s.hidden || s.width != sbWidthMin {
		t.Fatalf("past the narrowest: %d, hidden %v", s.width, s.hidden)
	}
	press(key.NameLeftArrow)
	if !s.hidden || !e.r.Source().Focused(&s.rz.drag) {
		t.Fatal("closed, its edge lost the focus")
	}
	press(key.NameRightArrow)
	if s.hidden || s.width != sbWidthMin {
		t.Errorf("opened again: %d, hidden %v", s.width, s.hidden)
	}
	press(key.NameHome)
	if !s.hidden {
		t.Error("Home doesn't close it")
	}
	press(key.NameEnd)
	if s.hidden {
		t.Error("End doesn't open it")
	}

	// the thread's pane, which grows to the left
	for _, m := range e.a.data.core.S.Timeline(ch).Msgs {
		if m.ReplyCount > 0 {
			e.a.OpenThread(ch, m.TS)
			break
		}
	}
	e.settle(800 * time.Millisecond)
	p := &e.a.secondary
	if !p.open() {
		t.Fatal("no thread")
	}
	tab(&p.rz)
	edge := p.rz.edge
	press(key.NameLeftArrow, key.NameLeftArrow)
	if p.rz.edge != edge-20 || p.width == 0 {
		t.Errorf("the pane's edge went from %d to %d, its width %d", edge, p.rz.edge, p.width)
	}
	press(key.NameHome)
	if p.width != theme.SecondaryMin {
		t.Errorf("Home: %d", p.width)
	}

	// a press anywhere else takes the focus from it
	if tab(&p.rz); p.rz.lit != 1 {
		t.Errorf("the pane's edge is lit %v", p.rz.lit)
	}
	if dir := os.Getenv("TACK_RESIZER_SHOTS"); dir != "" {
		e.shotTo(t, dir, "pane")
	}
	e.click(image.Pt(theme.RailW+e.a.sidebar.width+150, 60))
	e.until("the edge dark", 5*time.Second, func() bool { e.frame(); return p.rz.lit == 0 })

	// and a list of its own
	e.a.Navigate("dms")
	e.settle(500 * time.Millisecond)
	d := &e.a.sbWide
	tab(&d.rz)
	edge = d.rz.edge
	press(key.NameRightArrow)
	if d.rz.edge != edge+10 {
		t.Errorf("the list of conversations went from %d to %d", edge, d.rz.edge)
	}
	press(key.NameHome, key.NameLeftArrow)
	if d.rz.edge != sbWideMin {
		t.Errorf("at its narrowest it is %d", d.rz.edge)
	}
}

// The split view's as well.
func TestTackResizeSplitWithKeys(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1700, 900), 1)
	e.openChannel(ids["engenharia-geral"])
	e.settle(500 * time.Millisecond)
	e.a.OpenSplit("c/" + ids["deploys"])
	s := &e.a.split
	e.until("the split view", 10*time.Second, func() bool { e.frame(); return e.a.splitOpen() && s.maxW > 0 })
	e.settle(500 * time.Millisecond)
	for i := 0; !e.r.Source().Focused(&s.rz.drag); i++ {
		if i > 400 {
			t.Fatal("Tab doesn't get there")
		}
		e.r.MoveFocus(key.FocusForward)
		e.frame()
	}
	step := func(n key.Name) int {
		e.press(n, 0)
		e.frame()
		e.frame()
		return s.rz.edge
	}
	was := s.rz.edge
	if at := step(key.NameRightArrow); at != was+10 || s.mode != "manual" {
		t.Errorf("a step to the right: %d %q, from %d", at, s.mode, was)
	}
	if dir := os.Getenv("TACK_RESIZER_SHOTS"); dir != "" {
		e.shotTo(t, dir, "split")
	}
	if step(key.NameHome); s.width != splitMinW {
		t.Errorf("Home: %d", s.width)
	}
}

// Under the pointer the edge of a column is lit, a moment after.
func TestTackResizerLit(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1440, 900), 1)
	e.openChannel(ids["engenharia-geral"])
	e.settle(500 * time.Millisecond)
	r := &e.a.sidebar.rz
	at := f32.Pt(theme.RailW+float32(e.a.sidebar.width), 500)
	e.move(at)
	e.frame()
	if r.lit != 0 {
		t.Errorf("at once it is lit %v", r.lit)
	}
	e.until("the edge lit", 5*time.Second, func() bool { e.frame(); return r.lit == 1 })
	e.move(at.Add(f32.Pt(200, 0)))
	e.until("the edge dark", 5*time.Second, func() bool { e.frame(); return r.lit == 0 })
}

// A screen reader has the edge as a slider, and its steps move it.
func TestTackResizerAloud(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1440, 900), 1)
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	e.openChannel(ids["engenharia-geral"])
	e.settle(500 * time.Millisecond)
	find := func() app.AccessItem {
		t.Helper()
		e.frame()
		all := e.a.accessItems(&e.r, e.size)
		i := slices.IndexFunc(all, func(it app.AccessItem) bool { return it.Name == "Largura da barra lateral" })
		if i < 0 {
			t.Fatal("it isn't there")
		}
		return all[i]
	}
	it := find()
	if it.Role != app.AccessSlider || !it.Steps || it.Value == "" {
		t.Fatalf("it is %+v", it)
	}
	was := e.a.sidebar.width
	e.a.stepResizer(it.Name, false)
	e.frame()
	if e.a.sidebar.width != was-10 {
		t.Errorf("a step down: %d, from %d", e.a.sidebar.width, was)
	}
	for i := 0; i < 40 && !e.a.sidebar.hidden; i++ {
		e.a.stepResizer(it.Name, false)
		e.frame()
	}
	if !e.a.sidebar.hidden {
		t.Fatal("steps down never close it")
	}
	e.frame()
	it = find()
	e.a.stepResizer(it.Name, true)
	e.frame()
	if e.a.sidebar.hidden {
		t.Error("a step up doesn't open it again")
	}
	e.a.sidebar.intent, e.a.sidebar.mode = sbWidthMax, "manual"
	if it = find(); !strings.HasSuffix(it.Value, ", largura máxima") || it.Along != 1 {
		t.Errorf("at its widest it says %q, %v", it.Value, it.Along)
	}
}
