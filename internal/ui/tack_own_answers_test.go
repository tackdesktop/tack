package ui

import (
	"image"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/aloud"
	"github.com/some-du6e/clack/internal/ui/composer"
	"github.com/some-du6e/clack/internal/ui/shortcut"
	"github.com/some-du6e/clack/internal/ui/slackc"
)

// ownAt opens main in the main window and own in one of its own, as a screen reader has them.
func ownAt(t *testing.T, main, own string) (*ownEnv, map[string]string) {
	t.Helper()
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1280, 800), 1)
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	e.a.nav.told = true
	e.openChannel(ids[main])
	e.settle(400 * time.Millisecond)
	o := takeWindows(t, e, image.Pt(960, 720))
	e.a.OpenInWindow("c/" + ids[own])
	o.both("", 800*time.Millisecond, nil)
	return o, ids
}

// with is who the conversation with name is, and the conversation.
func (o *ownEnv) with(name string) (user, conv string) {
	o.tb.Helper()
	c := o.a.data.core
	for _, id := range c.S.ConvIDs() {
		if cv, ok := c.Conv(id); ok && cv.User != "" {
			if u, ok := c.User(cv.User); ok && strings.Contains(u.RealName+u.Name, name) {
				return cv.User, id
			}
		}
	}
	o.tb.Fatalf("no %s", name)
	return
}

func (o *ownEnv) press(name string) {
	o.tb.Helper()
	r, ok := o.reads(name)
	if !ok {
		o.tb.Fatalf("no %q in the window", name)
	}
	p := r.Min.Add(r.Size().Div(2))
	o.pointer(pointer.Move, p, 0, 0)
	o.pointer(pointer.Press, p, pointer.ButtonPrimary, 0)
	o.pointer(pointer.Release, p, 0, 0)
}

// pressMain presses name in the main window.
func (o *ownEnv) pressMain(name string) {
	o.tb.Helper()
	for _, it := range aloud.Read(&o.r, o.perfEnv.size) {
		if it.Name == name {
			o.click(it.At.Min.Add(it.At.Size().Div(2)))
			return
		}
	}
	o.tb.Fatalf("no %q in the main window", name)
}

// What is asked in a conversation's own window is answered in it, whatever is open in the
// main one, and what was under way as it closed holds nothing up.
func TestTackOwnWindowAnswers(t *testing.T) {
	o, ids := ownAt(t, "deploys", "engenharia-geral")
	a := o.a
	bruno, withBruno := o.with("Bruno")
	ana, withAna := o.with("Ana")
	at := func(w *ownWindow) (ch string) {
		a.inWindow(w, func() { ch = a.router.Current().Channel() })
		return ch
	}
	a.OpenProfile(image.Point{}, ana) // the main one draws first, and has a profile of its own
	a.inWindow(o.w, func() { a.OpenProfile(image.Point{}, bruno) })
	o.both("", 800*time.Millisecond, nil)
	o.press("Mensagem")
	o.both("the conversation, in the window it was asked in", 5*time.Second, func() bool { return at(o.w) == withBruno })
	if got := at(nil); got != ids["deploys"] {
		t.Errorf("the main window went to %s", got)
	}

	// what a command says comes up where it was written
	a.inWindow(o.w, func() { a.Navigate("c/" + ids["engenharia-geral"]) })
	o.both("its field", 5*time.Second, func() bool {
		c := o.w.face.pane.convos[ids["engenharia-geral"]+"/"]
		return c != nil && c.comp != nil
	})
	o.both("", 300*time.Millisecond, nil)
	o.press("Mensagem engenharia-geral")
	o.both("", 100*time.Millisecond, nil)
	o.own.Queue(key.EditEvent{Text: "/leave"})
	o.both("", 400*time.Millisecond, nil)
	o.stroke(key.NameEscape, 0) // the commands it offers
	o.stroke(key.NameReturn, 0)
	o.both("what the command says", 8*time.Second, func() bool { return o.w.face.toast.text != "" || a.toast.text != "" })
	if o.w.face.toast.text == "" {
		t.Errorf("it is said in the main window: %q", a.toast.text)
	}

	// people are added to the channel of the window
	a.inWindow(o.w, func() { a.OpenInviteToChannel(ids["deploys"], nil) })
	o.both("the dialog in the window", 5*time.Second, func() bool { return len(o.w.face.overlays) > 0 })
	if n := len(a.overlays); n != 0 {
		t.Errorf("%d in the main window", n)
	}

	// it closes with a dialog open and an answer on its way
	dialog := o.w.face.overlays[len(o.w.face.overlays)-1]
	elisa, withElisa := o.with("Elisa")
	a.inWindow(o.w, func() { a.OpenProfile(image.Point{}, elisa) })
	o.w.face.overlays = nil
	o.both("", 800*time.Millisecond, nil)
	o.press("Mensagem")
	a.inWindow(o.w, func() { a.ShowOverlay(dialog) })
	slackc.LockFrame()
	a.ownGone(o.w)
	slackc.UnlockFrame()
	if !dialog.Dismissed() {
		t.Error("the window's dialog goes on without it")
	}
	o.perfEnv.settle(time.Second)
	a.Navigate("c/" + ids["deploys"])
	a.OpenProfile(image.Point{}, ana)
	o.perfEnv.settle(800 * time.Millisecond)
	o.pressMain("Mensagem")
	o.until("the main window's own answer", 5*time.Second, func() bool { return at(nil) == withAna })
	o.perfEnv.settle(300 * time.Millisecond)
	if got := at(nil); got != withAna {
		t.Errorf("the main window went on to %s (%v)", got, got == withElisa)
	}
}

// Somebody never written to, picked in the search with ⌘Enter: the conversation is made
// first, and is in a window of its own all the same.
func TestTackOwnWindowForSomebodyNew(t *testing.T) {
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(1280, 800), 1)
	a := e.a
	e.openChannel(ids["deploys"])
	e.settle(300 * time.Millisecond)
	o := takeWindows(t, e, image.Pt(700, 600))
	name := ""
	for _, u := range s.WS.Users {
		if u.ID != a.model().SelfID && !u.IsBot && !u.Deleted && !slices.ContainsFunc(a.data.core.S.ConvIDs(), func(id string) bool { c, ok := a.data.core.Conv(id); return ok && c.User == u.ID }) {
			name = u.RealName
		}
	}
	if name == "" {
		t.Fatal("everybody was written to")
	}
	e.key("K", shortcut.Mod())
	e.settle(300 * time.Millisecond)
	e.typeText(name)
	e.settle(900 * time.Millisecond)
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	on := ""
	for range 6 { // past the group they are in
		e.key(key.NameDownArrow, 0)
		e.settle(50 * time.Millisecond)
		for _, it := range aloud.Read(&e.r, e.size) {
			if it.Focused && it.Kind == aloud.Button {
				on = it.Name
			}
		}
		if strings.HasPrefix(on, name) {
			break
		}
	}
	if !strings.HasPrefix(on, name) {
		t.Fatalf("on %q, want %s", on, name)
	}
	was := a.router.Current()
	e.key(key.NameReturn, shortcut.Mod())
	e.until("the conversation in a window", 8*time.Second, func() bool { return o.n == 1 || a.router.Current() != was })
	if o.n != 1 || a.router.Current() != was {
		t.Errorf("%d windows opened; the main one went from %s to %s", o.n, was, a.router.Current())
	}
}

// The focus comes to the main window while another's frame is being laid out, as when that
// frame closed it: it isn't taken for the other's, and lost.
func TestTackOwnWindowGivesTheFocusBack(t *testing.T) {
	o, _ := ownAt(t, "deploys", "engenharia-geral")
	a := o.a
	slackc.LockFrame()
	a.focused, o.w.face.focused = false, true
	told := make(chan struct{})
	a.inWindow(o.w, func() {
		go func() { a.configured(app.Config{Focused: true}); close(told) }()
		time.Sleep(50 * time.Millisecond)
	})
	slackc.UnlockFrame()
	<-told
	if !a.focused {
		t.Error("the main window doesn't know it is in front")
	}
}

// Signing out forgets the account's windows: they don't open again with the next one.
func TestTackOwnWindowsSignOut(t *testing.T) {
	o, _ := ownAt(t, "deploys", "engenharia-geral")
	a := o.a
	was := tautForgetSaved
	tautForgetSaved = func(string, slack.Creds) error { return nil }
	t.Cleanup(func() { tautForgetSaved = was })
	a.opts.SignOut = func() error { return nil }
	k := WorkspaceKey(a.Core())
	if len(a.prefs.OwnWindows[k]) != 1 {
		t.Fatalf("kept: %v", a.prefs.OwnWindows)
	}
	a.signOut()
	o.perfEnv.frame()
	if a.data != nil || len(a.owns) != 0 || len(a.prefs.OwnWindows[k]) != 0 {
		t.Errorf("signed out: %v, %d windows, kept %v", a.data == nil, len(a.owns), a.prefs.OwnWindows[k])
	}
}

// What a window is asked for is done in its order, what comes meanwhile too.
func TestWindowCalls(t *testing.T) {
	var c windowCalls
	got := ""
	say := func(s string) func(*app.Window) { return func(*app.Window) { got += s } }
	c.add(say("a"))
	c.add(func(*app.Window) { got += "b"; c.add(say("d")) })
	c.add(say("c"))
	c.run(nil)
	if c.run(nil); got != "abcd" {
		t.Error(got)
	}
}

// Nothing in a frame or in what was posted waits for the window's thread, which waits for
// them: tellWindow asks. Run does before it draws, and what it does at the events that
// come outside a frame.
func TestNothingWaitsForTheWindow(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	waits := regexp.MustCompile(`\ba\.win\.(Option|Perform|Run|Hide)\(`)
	may := map[string]string{
		"a.win.Option(mainWindowOptions()...)": "app.go", "a.win.Option(<-place...)": "app.go", "a.win.Option(app.StartHidden(true))": "app.go",
		"a.win.Option(app.Windowed.Option())": "runfromtray.go", "return a.win.Hide()": "runfromtray.go", // the ClosingEvent
		"a.win.Run(f)": "dock.go", "a.win.Run(func() { setCaption(hwnd, want) })": "caption_windows.go", // Windows: a thread for each window
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, l := range strings.Split(string(src), "\n") {
			if l = strings.TrimSpace(l); waits.MatchString(l) && !strings.HasPrefix(l, "//") && may[l] != f {
				t.Errorf("%s:%d: %s", f, i+1, l)
			}
		}
	}
}

// What was asked for in the split view opens in it, with the conversation beside as it was;
// with the split view closed by then, in the main one.
func TestTackSplitAnswers(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1700, 900), 1)
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	a := e.a
	e.openChannel(ids["deploys"])
	a.OpenSplit("c/" + ids["engenharia-geral"])
	e.settle(600 * time.Millisecond)
	ana := ""
	for _, id := range a.data.core.S.ConvIDs() {
		if c, ok := a.data.core.Conv(id); ok && c.User != "" && c.User != a.model().SelfID {
			ana = c.User
		}
	}
	a.inPane(paneSplit, func() { a.OpenProfileCard(image.Pt(1100, 300), ana) })
	e.until("the person's card", 5*time.Second, func() bool {
		for _, it := range aloud.Read(&e.r, e.size) {
			if it.Name == "Mensagem" {
				e.click(it.At.Min.Add(it.At.Size().Div(2)))
				return true
			}
		}
		return false
	})
	e.until("their conversation in the split view", 5*time.Second, func() bool {
		c, ok := a.data.core.Conv(a.splitTop().Channel())
		return ok && c.User == ana
	})
	if at := a.router.Current().Channel(); at != ids["deploys"] {
		t.Errorf("the main view went to %s", at)
	}

	var here func(func())
	pane, src := "", srcPrimary
	note := func() { pane, src = a.pane, a.navSrc }
	a.inPane(paneSplit, func() {
		a.navSrc = srcOverlay
		here = a.here()
		a.navSrc = srcPrimary
	})
	if here(note); pane != paneSplit || src != srcOverlay || a.pane != "" || a.navSrc != srcPrimary {
		t.Errorf("answered in %q from %v, and left at %q from %v", pane, src, a.pane, a.navSrc)
	}
	a.split.stack = nil
	if here(note); pane != "" {
		t.Errorf("answered in %q, which is closed", pane)
	}
}

// A canvas made from the tab bar of a window of its own is the tab there, once it is listed.
func TestOwnWindowNewCanvas(t *testing.T) {
	w := newTradingPlaces(t, image.Pt(1200, 800))
	a := w.a
	o := takeWindows(t, w.perfEnv, image.Pt(700, 600))
	for i, s := range w.sides[:2] { // the one of Slack's is the second
		if i == 1 {
			w.swap()
		}
		w.until("a workspace", 20*time.Second, func() bool { return w.front() == s && w.settled() })
	}
	ch := w.sides[1].chans()[0]
	w.openChannel(ch)
	a.OpenInWindow("c/" + ch)
	o.both("", 600*time.Millisecond, nil)
	a.inWindow(o.w, func() { a.newChannelCanvas(ch) })
	o.both("its tab", 10*time.Second, func() bool { return o.w.face.pane.chTab[ch] != 0 || a.chTab[ch] != 0 })
	if a.chTab[ch] != 0 || o.w.face.pane.chTab[ch] == 0 {
		t.Errorf("the main window is at its tab %d, the other at %d", a.chTab[ch], o.w.face.pane.chTab[ch])
	}
}

// A key that something in a window keeps for itself, as Escape while a message is edited, is
// that window's: another that is drawn in between leaves it so.
func TestTackOwnWindowEscape(t *testing.T) {
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(1280, 800), 1)
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	a, ch := e.a, ids["engenharia-geral"]
	s.World.Receive(ch, slack.Message{User: demo.SelfID, Text: "uma minha"})
	e.openChannel(ids["deploys"])
	e.settle(400 * time.Millisecond)
	o := takeWindows(t, e, image.Pt(960, 720))
	a.OpenInWindow("c/" + ch)
	o.both("its field", 5*time.Second, func() bool {
		c := o.w.face.pane.convos[ch+"/"]
		return c != nil && c.comp != nil
	})
	o.both("", 500*time.Millisecond, nil)
	o.press("Mensagem engenharia-geral")
	o.both("", 200*time.Millisecond, nil)
	o.stroke(key.NameUpArrow, 0)
	editing := func() (on bool) {
		a.inWindow(o.w, func() {
			on = a.convos[ch+"/"].list.(interface{ EditComposer() *composer.Composer }).EditComposer() != nil
		})
		return on
	}
	o.both("the edit", 5*time.Second, editing)
	o.both("", 300*time.Millisecond, nil)
	o.own.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	o.frame() // the main one is drawn first
	o.both("the edit ended", 2*time.Second, func() bool { return !editing() })
}
