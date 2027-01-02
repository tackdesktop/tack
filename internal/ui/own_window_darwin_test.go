package ui

import (
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/app/cocoatest"
	"gioui.org/io/event"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/fakeslack"
	"github.com/some-du6e/clack/internal/imgcache"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/store"
	"github.com/some-du6e/clack/internal/ui/slackc"
)

// A conversation's own window is one of the system's: it has the focus and what is typed,
// ⌘W closes it and not the app's, and it opens again where it was. Only where windows may
// open (CLACK_MACOS_WINDOW_TESTS).
func TestMacOwnWindow(t *testing.T) {
	if !macWindowTests {
		t.Skip("CLACK_MACOS_WINDOW_TESTS not set")
	}
	fs, err := fakeslack.Start(fakeslack.Small)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fs.Close() })
	home := t.TempDir()
	cache := filepath.Join(home, "cache")
	first := make(chan uintptr, 1)
	a := New(Options{ConfigDir: home, NoRealtime: true, Started: time.Now(), OnWindowEvent: func(e event.Event) {
		if e, ok := e.(app.AppKitViewEvent); ok && e.View != 0 {
			select {
			case first <- e.View:
			default:
			}
		}
	}}, imgcache.New(fs.Fetch, "", nil))
	a.Attach(core.New(slack.New(fs.Creds()), store.New(cache)), cache)
	views := make(chan uintptr, 4)
	gone := make(chan bool, 4)
	ownEventHook = func(_ *ownWindow, e event.Event) {
		switch e := e.(type) {
		case app.AppKitViewEvent:
			if e.View != 0 {
				views <- e.View
			}
		case app.DestroyEvent:
			gone <- true
		}
	}
	defer func() { ownEventHook = nil }()
	done := make(chan error, 1)
	go func() { done <- a.Run() }()
	wait := func(what string, c chan uintptr) uintptr {
		t.Helper()
		select {
		case v := <-c:
			return v
		case <-time.After(60 * time.Second):
			t.Fatalf("no view of %s", what)
		}
		return 0
	}
	main := wait("the main window", first)
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			slackc.LockFrame()
			yes := ok()
			slackc.UnlockFrame()
			if yes {
				return
			}
		}
		t.Fatalf("%s: not in 30s", what)
	}
	until("the workspace", func() bool {
		return a.data != nil && !a.data.booted.IsZero() && a.router.Current().Channel() != ""
	})
	ch := ""
	slackc.LockFrame()
	for _, id := range a.Core().S.ConvIDs() {
		if c, ok := a.Core().Conv(id); ok && c.Member && !c.IsArchived && id != a.router.Current().Channel() {
			ch = id
			break
		}
	}
	slackc.UnlockFrame()
	a.Post(func() {
		sz, least := a.ownSize(false)
		t.Logf("the main window is %v at %v px per dp, its own is to be %v, at least %v", a.winSize, a.pxPerDp, sz, least)
		a.OpenInWindow("c/" + ch)
	})
	view := wait("the conversation's window", views)
	until("its composer", func() bool {
		return len(a.owns) == 1 && a.owns[0].face.pane.convos[ch+"/"] != nil && a.owns[0].face.pane.convos[ch+"/"].comp != nil
	})
	time.Sleep(time.Second)
	state := func(v uintptr) (s cocoatest.Window) {
		onMain(func() { s = cocoatest.State(v) })
		return s
	}
	t.Logf("the main window: %+v", state(main))
	t.Logf("its own: %+v", state(view))
	if m, o := state(main).ScreenFrame, state(view).ScreenFrame; o.X != m.X+ownCascade || o.Y != m.Y+ownCascade || o.W != 960 || o.H != 720 {
		t.Errorf("it is at %+v, and the main window at %+v", o, m)
	}
	if dir := os.Getenv("TACK_SHOTS"); dir != "" {
		cmd := exec.Command("/usr/sbin/screencapture", "-x", filepath.Join(dir, "own-window.png"))
		cmd.WaitDelay = time.Second
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Logf("no picture: %v %s", err, out)
		}
	}

	// what is typed goes to it
	onMain(func() { cocoatest.OrderFront(view) })
	until("its focus", func() bool { return a.owns[0].face.focused && !a.focused })
	onMain(func() { cocoatest.SendKey(view, cocoatest.KeyA, 0) })
	field := func() string {
		b, _ := a.owns[0].face.pane.convos[ch+"/"].comp.(composerBox)
		return b.DocText()
	}
	until("the letter in its field", func() bool { return strings.EqualFold(field(), "a") })

	// what it has the main window do, which comes forward: the main window's thread is
	// waited for by nobody it waits for
	front := func(what string, f func()) {
		t.Helper()
		onMain(func() { cocoatest.OrderFront(view) })
		until("its focus, before "+what, func() bool { return a.owns[0].face.focused && !a.focused })
		f()
		until("the main window's focus, after "+what, func() bool { return a.focused && !a.owns[0].face.focused })
		t.Logf("%s: done", what)
	}
	for range 3 {
		front("⌘K", func() { onMain(func() { cocoatest.SendKey(view, 0x28, cocoatest.Cmd) }) })
		front("the menu bar's Threads", func() { a.Post(func() { a.menuBarInMain(func() { a.Navigate("threads") }) }) })
		front("Open in main view", func() {
			a.Post(func() { a.inWindow(a.owns[0], func() { a.OpenInMain("c/" + ch) }) })
		})
	}

	// ⌘W is its own
	onMain(func() { cocoatest.OrderFront(view) })
	until("its focus", func() bool { return a.owns[0].face.focused && !a.focused })
	place := image.Rectangle{}
	slackc.LockFrame()
	place = a.owns[0].bounds
	slackc.UnlockFrame()
	took := false
	onMain(func() { took = cocoatest.KeyEquivalent("w", cocoatest.Cmd) })
	t.Logf("⌘W taken: %v; it was at %v", took, place)
	select {
	case <-gone:
	case <-time.After(20 * time.Second):
		t.Fatal("⌘W left the window open")
	}
	until("the app without it", func() bool { return len(a.owns) == 0 })
	if s := state(main); !s.Visible {
		t.Errorf("⌘W took the main window along: %+v", s)
	}
	until("the main window's focus, after ⌘W", func() bool { return a.focused })

	// again, with the letter, and then the app goes with it open
	a.Post(func() { a.OpenInWindow("c/" + ch) })
	view = wait("the window again", views)
	until("its letter again", func() bool {
		return len(a.owns) == 1 && a.owns[0].face.pane.convos[ch+"/"] != nil && a.owns[0].face.pane.convos[ch+"/"].comp != nil && strings.EqualFold(field(), "a")
	})
	until("its place", func() bool { return !a.owns[0].bounds.Empty() })
	a.Raise() // the main window goes first, and the other is in front then
	until("the main window's focus", func() bool { return a.focused })
	a.Post(func() { a.Quit() })
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Error("Run didn't return")
		if dir := os.Getenv("TACK_SHOTS"); dir != "" {
			buf := make([]byte, 4<<20)
			_ = os.WriteFile(filepath.Join(dir, "goroutines.txt"), buf[:runtime.Stack(buf, true)], 0o644)
		}
		return
	}
	if n := len(views); n > 0 {
		t.Errorf("%d more windows came up", n)
	}
	if got := a.prefs.OwnWindows[WorkspaceKey(a.Core())]; len(got) != 1 || got[0].Route != "c/"+ch || got[0].Bounds == nil {
		t.Errorf("to open again with the app: %+v", got)
	}
}
