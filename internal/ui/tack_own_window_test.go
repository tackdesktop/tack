package ui

import (
	"image"
	"image/png"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/gpu/headless"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/aloud"
	"github.com/some-du6e/clack/internal/ui/shortcut"
	"github.com/some-du6e/clack/internal/ui/slackc"
)

// ownEnv draws a conversation's own window, beside the perfEnv's main one.
type ownEnv struct {
	*perfEnv
	w    *ownWindow
	own  input.Router
	ops  op.Ops
	size image.Point
	gpu2 *headless.Window
	n    int
}

// takeWindows has the windows that open drawn by the test, the last one (o.w), and
// counts them.
func takeWindows(t *testing.T, e *perfEnv, size image.Point) *ownEnv {
	t.Helper()
	o := &ownEnv{perfEnv: e, size: size}
	was := openOwnWindow
	openOwnWindow = func(w *ownWindow) { o.w, o.own, o.n = w, input.Router{}, o.n+1 }
	t.Cleanup(func() {
		e.a.closeOwnWindows()
		openOwnWindow = was
	})
	return o
}

func (o *ownEnv) draw() {
	e := o.perfEnv
	o.ops.Reset()
	scale := e.scale
	if scale == 0 {
		scale = 1
	}
	ev := app.FrameEvent{Now: time.Now(), Size: o.size, Metric: unit.Metric{PxPerDp: scale, PxPerSp: scale}, Source: o.own.Source()}
	o.w.frame(ev, &o.ops)
	o.own.Frame(&o.ops)
}

// both draws both windows until cond, or for d.
func (o *ownEnv) both(what string, d time.Duration, cond func() bool) {
	o.tb.Helper()
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		o.frame()
		o.draw()
		if cond != nil && cond() {
			return
		}
	}
	if cond != nil {
		o.tb.Fatalf("%s: not within %v", what, d)
	}
}

func (o *ownEnv) pointer(kind pointer.Kind, p image.Point, b pointer.Buttons, mods key.Modifiers) {
	o.own.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Position: f32.Pt(float32(p.X), float32(p.Y)), Buttons: b, Modifiers: mods})
	o.draw()
}

func (o *ownEnv) tap(p image.Point) {
	o.pointer(pointer.Move, p, 0, 0)
	o.pointer(pointer.Press, p, pointer.ButtonPrimary, 0)
	o.pointer(pointer.Release, p, 0, 0)
	o.draw()
}

func (o *ownEnv) stroke(name key.Name, mods key.Modifiers) {
	o.own.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press}, key.Event{Name: name, Modifiers: mods, State: key.Release})
	o.draw()
	o.draw()
}

func (o *ownEnv) shot(dir, name string) {
	if dir == "" {
		return
	}
	if o.gpu2 == nil {
		g, err := headless.NewWindow(o.size.X, o.size.Y)
		if err != nil {
			o.tb.Fatal(err)
		}
		o.gpu2 = g
		o.tb.Cleanup(g.Release)
	}
	if err := o.gpu2.Frame(&o.ops); err != nil {
		o.tb.Fatal(err)
	}
	img := image.NewRGBA(image.Rectangle{Max: o.size})
	if err := o.gpu2.Screenshot(img); err != nil {
		o.tb.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		o.tb.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		o.tb.Fatal(err)
	}
}

// reads is what the window says to a screen reader: where a name is.
func (o *ownEnv) reads(name string) (image.Rectangle, bool) {
	for _, it := range aloud.Read(&o.own, o.size) {
		if it.Name == name {
			return it.At, true
		}
	}
	return image.Rectangle{}, false
}

// A conversation opened in a window of its own is whole there, and apart from the main
// window's: where it goes, what opens in it and what it writes stay in it.
func TestTackOwnWindow(t *testing.T) {
	dir := os.Getenv("TACK_SHOTS")
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1280, 800), 1)
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	a := e.a
	eng, geral := ids["engenharia-geral"], ids["deploys"]
	e.openChannel(geral)
	e.settle(400 * time.Millisecond)
	o := takeWindows(t, e, image.Pt(960, 720))
	has := func(name string) func() bool { return func() bool { _, ok := o.reads(name); return ok } }
	press := func(name string) {
		t.Helper()
		r, ok := o.reads(name)
		if !ok {
			t.Fatalf("the window has no %q", name)
		}
		o.tap(r.Min.Add(r.Size().Div(2)))
	}

	a.OpenInWindow("c/" + eng)
	if o.w == nil || len(a.owns) != 1 {
		t.Fatalf("no window opened (%d)", len(a.owns))
	}
	o.both("its messages", 10*time.Second, has("3 respostas"))
	o.both("", 300*time.Millisecond, nil)
	o.shot(dir, "own-1-channel")
	if a.own != nil || a.router.Current().Channel() != geral {
		t.Fatalf("the main window lost its place: %q", a.router.Current())
	}
	if a.lastChannel != geral {
		t.Errorf("the next start would open %q", a.lastChannel)
	}

	// the same conversation again brings the window forward
	a.OpenInWindow("c/" + eng)
	if len(a.owns) != 1 {
		t.Fatal("a second window for the same conversation")
	}

	// its thread opens beside it, and the main window has none
	press("3 respostas")
	o.both("the thread", 5*time.Second, has("Fechar"))
	o.both("", 300*time.Millisecond, nil)
	o.shot(dir, "own-2-thread")
	if a.secondary.kind != secNone {
		t.Errorf("the thread opened in the main window")
	}
	if !has("Mensagens")() {
		t.Errorf("960 wide, the thread took the conversation's place")
	}
	// narrow, it takes the conversation's place, and gives it back
	o.size = image.Pt(480, 640)
	o.gpu2 = nil
	o.both("", 300*time.Millisecond, nil)
	o.shot(dir, "own-3-narrow-thread")
	if has("Mensagens")() {
		t.Errorf("480 wide, the conversation is still beside its thread")
	}
	if has("Fechar")() {
		t.Error("480 wide, the thread has an x, and not only the arrow back")
	}
	press("Voltar")
	o.both("the conversation back", 5*time.Second, has("Mensagens"))
	o.both("", 300*time.Millisecond, nil)
	o.shot(dir, "own-4-narrow")

	// a menu opens in it, with the way to the main window
	press("Mais ações")
	o.both("", 300*time.Millisecond, nil)
	o.shot(dir, "own-5-menu")
	if len(a.overlays) != 0 {
		t.Errorf("the menu opened in the main window too")
	}
	if !has("Abrir na visualização principal")() || has("Abrir em nova janela")() || has("Abrir ao lado")() {
		t.Errorf("the menu: in the main view %v, in a new window %v, beside %v",
			has("Abrir na visualização principal")(), has("Abrir em nova janela")(), has("Abrir ao lado")())
	}
	o.stroke(key.NameEscape, 0)
	o.both("the menu closed", 2*time.Second, func() bool { return !has("Abrir na visualização principal")() })

	// F6 and Tab go round this window, and the arrows through its bars
	o.both("", 300*time.Millisecond, nil)
	secs := map[string]bool{}
	for range 4 {
		o.stroke(key.NameF6, 0)
		o.draw()
		secs[o.w.face.nav.at] = true
	}
	if len(secs) != 2 || !secs[secTop] || !secs[secPrimary] {
		t.Errorf("F6 goes through %v", secs)
	}
	for i := 0; i < 4 && o.w.face.nav.at != secPrimary; i++ {
		o.stroke(key.NameF6, 0)
	}
	stops := map[event.Tag]bool{}
	for range 40 {
		o.stroke(key.NameTab, 0)
		o.draw()
		stops[o.own.Source().FocusTag()] = true
	}
	if !stops[o.w.face.pane.convos[eng+"/"].comp.(composerBox).FocusTag()] || len(stops) < 8 {
		t.Errorf("Tab gets to %d places, the field %v", len(stops), stops[o.w.face.pane.convos[eng+"/"].comp.(composerBox).FocusTag()])
	}

	// what is written in it is sent, and the field is this window's
	r, ok := o.reads("Mensagem engenharia-geral")
	if !ok {
		t.Fatal("no message field")
	}
	o.tap(r.Min.Add(r.Size().Div(2)))
	st := o.own.EditorState()
	o.own.Queue(key.EditEvent{Range: st.Selection.Range, Text: "Da outra janela"})
	o.draw()
	o.draw()
	n := len(a.data.core.S.Timeline(eng).Msgs)
	o.stroke(key.NameReturn, 0)
	o.both("the message sent", 5*time.Second, func() bool { return len(a.data.core.S.Timeline(eng).Msgs) > n })
	o.both("", 300*time.Millisecond, nil)
	o.shot(dir, "own-6-sent")

	// a conversation followed in it stays in it, and Back returns
	a.inWindow(o.w, func() { a.Navigate("c/" + geral) })
	o.both("", 300*time.Millisecond, nil)
	if got := o.w.face.router.Current().Channel(); got != geral {
		t.Errorf("the window went to %q", got)
	}
	press("Voltar no histórico")
	o.both("", 200*time.Millisecond, nil)
	if got := o.w.face.router.Current().Channel(); got != eng {
		t.Errorf("Back went to %q", got)
	}

	// closed, it is gone from everywhere, and the next one has its size
	o.w.size = image.Pt(480, 640)
	w := o.w
	slackc.LockFrame()
	a.ownGone(w)
	slackc.UnlockFrame()
	if len(a.owns) != 0 || a.prefs.OwnWindowW != 480 || a.prefs.OwnWindowH != 640 {
		t.Errorf("closed: %d windows, the size kept %dx%d", len(a.owns), a.prefs.OwnWindowW, a.prefs.OwnWindowH)
	}
	e.settle(200 * time.Millisecond)
}

// A workspace's windows open again with it, where they were, and one the person closed
// doesn't.
func TestTackOwnWindowsAgain(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1280, 800), 1)
	a := e.a
	eng, deploys := ids["engenharia-geral"], ids["deploys"]
	e.openChannel(deploys)
	e.settle(400 * time.Millisecond)
	o := takeWindows(t, e, image.Pt(500, 600))
	msgs := a.data.core.S.Timeline(eng)
	a.OpenInWindow("c/" + eng)
	o.both("its messages", 10*time.Second, func() bool { msgs = a.data.core.S.Timeline(eng); return msgs != nil && len(msgs.Msgs) > 2 })
	o.w.bounds, o.w.size = image.Rect(300, 200, 800, 800), image.Pt(500, 600)
	root := ""
	for _, m := range msgs.Msgs {
		if m.ReplyCount > 0 {
			root = m.TS
		}
	}
	a.OpenInWindow("c/" + eng + "/t/" + root)
	o.both("the thread", 2*time.Second, func() bool { return o.w.face.secondary.kind == secThread })
	want := []string{"c/" + eng, "c/" + eng + "/t/" + root}
	routes := func() (out []string) {
		for _, w := range a.owns {
			out = append(out, w.place().Route)
		}
		return out
	}
	if got := routes(); !slices.Equal(got, want) {
		t.Fatalf("the windows are %q, want %q", got, want)
	}

	var first, thread func(f func()) // what is asked in each as it goes
	a.inWindow(a.owns[0], func() { first = a.here() })
	a.inWindow(a.owns[1], func() { thread = a.here() })
	in := func(here func(f func())) (w *ownWindow) {
		here(func() { w = a.own })
		return w
	}
	a.closeOwnWindows() // the workspace goes
	if in(first) != nil {
		t.Error("with no window, an answer isn't in the main one")
	}
	key := WorkspaceKey(a.Core())
	if len(a.owns) != 0 || len(a.prefs.OwnWindows[key]) != 2 {
		t.Fatalf("gone with the workspace: %d windows, %d kept", len(a.owns), len(a.prefs.OwnWindows[key]))
	}
	if b := a.prefs.OwnWindows[key][0].Bounds; b == nil || b.rect() != image.Rect(300, 200, 800, 800) {
		t.Errorf("the first one's place is %v", b)
	}
	n := o.n
	a.reopenOwnWindows(a.data) // and comes back
	if got := routes(); o.n != n+2 || !slices.Equal(got, want) {
		t.Errorf("back with it: %q, want %q", got, want)
	}
	if in(first) != a.owns[0] || in(thread) != a.owns[1] {
		t.Error("an answer isn't in the window that is open again")
	}
	a.ownGone(a.owns[0]) // the person closes one
	if got := a.prefs.OwnWindows[key]; len(got) != 1 || got[0].Route != want[1] {
		t.Errorf("one closed, %v is kept", got)
	}
	a.ownGone(a.owns[0])
	if got := a.prefs.OwnWindows[key]; len(got) != 0 {
		t.Errorf("all closed, %v is kept", got)
	}
}

// ⌘ (Ctrl elsewhere) with a click on a conversation opens it in a window of its own, and
// the menus that open it beside do too.
func TestTackOwnWindowFrom(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1280, 800), 1)
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	a := e.a
	eng, deploys := ids["engenharia-geral"], ids["deploys"]
	e.openChannel(eng)
	e.settle(500 * time.Millisecond)
	o := takeWindows(t, e, image.Pt(500, 600))
	at := func(name string) image.Point {
		t.Helper()
		for _, it := range aloud.Read(&e.r, e.size) {
			if n, _, _ := strings.Cut(it.Name, ","); n == name {
				return it.At.Min.Add(it.At.Size().Div(2))
			}
		}
		t.Fatalf("no %q in the window", name)
		return image.Point{}
	}
	with := func(p image.Point, b pointer.Buttons, mods key.Modifiers) {
		pt := f32.Pt(float32(p.X), float32(p.Y))
		e.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: pt, Modifiers: mods},
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: b, Position: pt, Modifiers: mods},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: pt, Modifiers: mods})
		for range 4 {
			e.frame()
		}
	}
	with(at("deploys"), pointer.ButtonPrimary, shortcut.Mod())
	if len(a.owns) != 1 || a.owns[0].place().Route != "c/"+deploys || a.router.Current().Channel() != eng {
		t.Fatalf("⌘-click opened %d windows, and the main one is at %q", len(a.owns), a.router.Current())
	}
	o.both("", 200*time.Millisecond, nil)
	a.closeOwnWindows()

	with(at("deploys"), pointer.ButtonSecondary, 0)
	e.settle(300 * time.Millisecond)
	e.shotTo(t, os.Getenv("TACK_SHOTS"), "own-7-sidebar-menu")
	with(at("Abrir em nova janela"), pointer.ButtonPrimary, 0)
	if len(a.owns) != 1 || a.owns[0].place().Route != "c/"+deploys {
		t.Fatalf("the menu opened %d windows", len(a.owns))
	}

	// ⌘-click, in it, on a link to a message of its own: each asked the other for it, and the
	// app was gone
	o.both("", 200*time.Millisecond, nil)
	w, msgs := a.owns[0], a.data.core.S.Timeline(eng).Msgs
	a.inWindow(w, func() {
		a.WithClickMods(shortcut.Mod(), func() { a.Navigate("c/" + deploys + "/m/" + msgs[0].TS) })
	})
	if len(a.owns) != 1 || a.owns[0] != w || a.own != nil {
		t.Errorf("a link to itself: %d windows", len(a.owns))
	}
	// and in the one that gives its place, with as many as there can be
	for _, name := range []string{"engenharia-geral", "alertas", "incidentes", "vendas-geral"} {
		a.OpenInWindow("c/" + ids[name])
	}
	for id := range maps.Values(ids) {
		if len(a.owns) < ownMost {
			a.OpenInWindow("c/" + id)
		}
	}
	w = a.owns[0]
	var to string
	for id := range maps.Values(ids) {
		if !slices.ContainsFunc(a.owns, func(w *ownWindow) bool { return w.shows(Route("c/" + id)) }) {
			to = id
		}
	}
	a.inWindow(w, func() {
		a.WithClickMods(shortcut.Mod(), func() { a.Navigate("c/" + to) })
	})
	if n := len(a.owns); n != ownMost || to == "" || !w.shows(Route("c/"+to)) || a.owns[n-1] != w {
		t.Errorf("with %d windows, %q isn't in the one open for the longest", n, to)
	}
}

// ⌘Enter opens what is picked with the keys in a window of its own: a result of the
// search, a line of the sidebar, a line of the DMs. ⇧⌘W has the last one closed back.
func TestTackOwnWindowKeys(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1280, 800), 1)
	a := e.a
	eng, deploys := ids["engenharia-geral"], ids["deploys"]
	e.openChannel(eng)
	e.settle(500 * time.Millisecond)
	o := takeWindows(t, e, image.Pt(500, 600))
	routes := func() (out []string) {
		for _, w := range a.owns {
			out = append(out, w.place().Route)
		}
		return out
	}
	enter := func(what, want string) {
		t.Helper()
		e.key(key.NameReturn, shortcut.Mod())
		for range 4 {
			e.frame()
		}
		if got := routes(); len(got) != 1 || got[0] != want {
			t.Fatalf("%s: the windows are %q, want %q", what, got, want)
		}
		if at := a.router.Current(); at.Channel() != eng && at.Page() != "dms" {
			t.Errorf("%s: the main window went to %q", what, at)
		}
		o.both("", 100*time.Millisecond, nil)
	}
	shut := func() {
		t.Helper()
		o.stroke("W", shortcut.Mod())
		slackc.LockFrame()
		for _, w := range slices.Clone(a.owns) {
			if w.closed {
				a.ownGone(w)
			}
		}
		slackc.UnlockFrame()
		if len(a.owns) != 0 {
			t.Fatal("⌘W doesn't close it")
		}
		e.frame()
	}

	e.key("K", shortcut.Mod())
	e.settle(300 * time.Millisecond)
	e.typeText("deploys")
	e.settle(500 * time.Millisecond)
	e.key(key.NameDownArrow, 0)
	e.settle(100 * time.Millisecond)
	enter("the search", "c/"+deploys)
	if a.overlayOpen() {
		t.Error("the search stays open")
	}
	shut()

	e.key("W", shortcut.Mod()|key.ModShift)
	e.settle(100 * time.Millisecond)
	if got := routes(); len(got) != 1 || got[0] != "c/"+deploys {
		t.Fatalf("the last one closed: %q", got)
	}
	o.both("", 100*time.Millisecond, nil)
	shut()
	a.ownShut = nil
	e.key("W", shortcut.Mod()|key.ModShift)
	e.settle(100 * time.Millisecond)
	if len(a.owns) != 0 {
		t.Error("a window out of nowhere")
	}

	e.toSection(t, secSidebar)
	e.settle(100 * time.Millisecond)
	k := &a.sidebar.kb
	for range 60 {
		if r := a.sidebar.rowAtPos(a.sidebar.sbPos(k.key)); r != nil && r.kind == sbConv && r.key == deploys {
			break
		}
		e.key(key.NameUpArrow, 0) // from the one that is open, which is under it
		e.frame()
		e.frame()
	}
	enter("the sidebar", "c/"+deploys)
	shut()

	a.Navigate("dms")
	e.settle(800 * time.Millisecond)
	e.toSection(t, secSidebar)
	e.key(key.NameDownArrow, 0)
	e.settle(100 * time.Millisecond)
	e.key(key.NameReturn, shortcut.Mod())
	e.settle(100 * time.Millisecond)
	if got := routes(); len(got) != 1 || !strings.HasPrefix(got[0], "c/") || a.router.Current().Page() != "dms" {
		t.Errorf("the DMs: the windows are %q, and the main one is at %q", got, a.router.Current())
	}
}

// A thread has a window to itself, dark as the rest, and a window left alone draws
// nothing.
func TestTackOwnWindowThread(t *testing.T) {
	dir := os.Getenv("TACK_SHOTS")
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1280, 800), 1)
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	a := e.a
	eng := ids["engenharia-geral"]
	e.openChannel(eng)
	e.settle(500 * time.Millisecond)
	e.setDark(true)
	o := takeWindows(t, e, image.Pt(420, 640))
	msgs := a.data.core.S.Timeline(eng).Msgs
	root := msgs[slices.IndexFunc(msgs, func(m slack.Message) bool { return m.ReplyCount > 0 })].TS
	a.OpenInWindow("c/" + eng + "/t/" + root)
	o.both("its replies", 5*time.Second, func() bool { _, ok := o.reads("Também consigo"); return ok || o.w.face.secondary.kind == secThread })
	o.both("", 600*time.Millisecond, nil)
	o.shot(dir, "own-8-thread-dark")
	if a.secondary.kind != secNone {
		t.Error("the thread opened in the main window")
	}
	if o.w.title == "" {
		t.Error("the window has no title")
	}

	aloud.Set(false)
	o.both("", time.Second, nil) // what is under way ends
	n := 0
	ownInvalidateHook = func(*ownWindow) { n++ }
	defer func() { ownInvalidateHook = nil }()
	for range 40 {
		o.draw()
		time.Sleep(10 * time.Millisecond)
	}
	if n > 4 {
		t.Errorf("left alone, the window asked for %d frames in 40", n)
	}

	// a person's profile opens in it, and closes back to the thread
	aloud.Set(true)
	o.both("", 200*time.Millisecond, nil)
	tap := func(name string) {
		t.Helper()
		r, ok := o.reads(name)
		if !ok {
			t.Fatalf("no %q", name)
		}
		o.tap(r.Min.Add(r.Size().Div(2)))
		o.both("", 600*time.Millisecond, nil)
	}
	tap("Bruno Amostra")
	o.shot(dir, "own-9-profile-dark")
	if o.w.face.secondary.kind != secProfile || a.secondary.kind != secNone {
		t.Fatalf("the profile: in the window %v, in the main one %v", o.w.face.secondary.kind, a.secondary.kind)
	}
	thread := "c/" + eng + "/t/" + root
	if got := o.w.place().Route; got != thread {
		t.Errorf("with a profile over it, it opens again at %s", got)
	}
	if a.OpenInWindow(thread); len(a.owns) != 1 {
		t.Errorf("asked for again, the thread has %d windows", len(a.owns))
	}
	tap("Fechar")
	if len(a.owns) != 1 || o.w.face.secondary.kind != secThread {
		t.Errorf("the profile closed: %d windows, showing %v", len(a.owns), o.w.face.secondary.kind)
	}
}

// A workspace takes its windows along when it goes behind another, and has them again in
// front, with what was being written.
func TestTackOwnWindowsOfTwo(t *testing.T) {
	w := newTradingPlaces(t, image.Pt(1200, 800))
	a := w.a
	o := takeWindows(t, w.perfEnv, image.Pt(700, 600))
	w.until("the first", 20*time.Second, func() bool { return w.front() == w.sides[0] && w.settled() })
	first, second := w.sides[0].chans(), w.sides[1].chans()
	w.openChannel(first[0])
	a.OpenInWindow("c/" + first[1])
	field := func() (text string, ok bool) {
		if o.w == nil || o.w.face.pane.convos[first[1]+"/"] == nil {
			return "", false
		}
		b, ok := o.w.face.pane.convos[first[1]+"/"].comp.(composerBox)
		if !ok {
			return "", false
		}
		return b.DocText(), true
	}
	o.both("its field", 5*time.Second, func() bool { _, ok := field(); return ok })
	o.both("", 300*time.Millisecond, nil)
	o.stroke(key.NameF6, 0)
	o.stroke(key.NameF6, 0)
	st := o.own.EditorState()
	o.own.Queue(key.EditEvent{Range: st.Selection.Range, Text: "sem terminar"})
	o.draw()
	o.draw()
	if got, _ := field(); got != "sem terminar" {
		t.Fatalf("the window's field has %q", got)
	}
	var answer func(func()) // to what was asked in that window
	a.inWindow(o.w, func() { answer = a.Here() })

	w.swap()
	w.until("the other in front", 20*time.Second, func() bool { return w.front() == w.sides[1] && w.settled() })
	if len(a.owns) != 0 {
		t.Fatalf("%d windows of the one behind", len(a.owns))
	}
	w.openChannel(second[0])
	a.OpenInWindow("c/" + second[0])
	o.both("", 300*time.Millisecond, nil)
	if len(a.owns) != 1 {
		t.Fatalf("the other has %d windows", len(a.owns))
	}
	var at Route
	var in *ownWindow
	a.postTo(w.sides[0].core, func() { answer(func() { at, in = a.router.Current(), a.own }) }) // it comes with the workspace behind
	o.both("", 300*time.Millisecond, nil)
	if at != "" {
		t.Errorf("the answer came up at %s, in the other workspace", at)
	}

	w.swap()
	w.until("the first again", 20*time.Second, func() bool { return w.front() == w.sides[0] && w.settled() && len(a.owns) == 1 })
	if got := a.owns[0].place().Route; got != "c/"+first[1] {
		t.Errorf("its window is at %q, want %q", got, "c/"+first[1])
	}
	o.both("what was being written", 5*time.Second, func() bool { got, _ := field(); return got == "sem terminar" })
	o.both("the answer", 5*time.Second, func() bool { return at != "" })
	if in != a.owns[0] || at != Route("c/"+first[1]) {
		t.Errorf("the answer came up at %s, not in its window (in the main one: %v)", at, in == nil)
	}
}
