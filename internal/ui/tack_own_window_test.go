package ui

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/some-du6e/clack/internal/ui/aloud"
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
}

// takeWindows has the windows that open drawn by the test: the last one.
func takeWindows(t *testing.T, e *perfEnv, size image.Point) *ownEnv {
	t.Helper()
	o := &ownEnv{perfEnv: e, size: size}
	was := openOwnWindow
	openOwnWindow = func(w *ownWindow) { o.w, o.own = w, input.Router{} }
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
	press("Fechar")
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
