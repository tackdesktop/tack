//go:build darwin && cgo

package ui

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/app/cocoatest"
	"gioui.org/io/event"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/fakeslack"
	"github.com/some-du6e/clack/internal/imgcache"
	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/store"
	"github.com/some-du6e/clack/internal/ui/popups"
)

// TestMacReadAloud is what VoiceOver is told of the real main window
// (CLACK_MACOS_WINDOW_TESTS=1, ci's macos job): its things by name, each where it
// is drawn, and pressed as the reader presses them. VoiceOver itself isn't run.
func TestMacReadAloud(t *testing.T) {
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
	views := make(chan uintptr, 1)
	a := New(Options{ConfigDir: home, NoRealtime: true, Started: time.Now(), OnWindowEvent: func(e event.Event) {
		if e, ok := e.(app.AppKitViewEvent); ok && e.View != 0 {
			select {
			case views <- e.View:
			default:
			}
		}
	}}, imgcache.New(fs.Fetch, "", nil))
	a.Attach(core.New(slack.New(fs.Creds()), store.New(cache)), cache)
	done := make(chan error, 1)
	go func() { done <- a.Run() }()
	var view uintptr
	select {
	case view = <-views:
	case <-time.After(60 * time.Second):
		t.Fatal("no AppKitViewEvent")
	}
	read := func() (all []cocoatest.Access) {
		onMain(func() { all = cocoatest.ReadAccess(view) })
		return all
	}
	find := func(what string, ok func(cocoatest.Access) bool) int {
		t.Helper()
		for end := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			all := read()
			for i, it := range all {
				if ok(it) {
					return i
				}
			}
			if time.Now().After(end) {
				t.Fatalf("%s isn't there, of %d: %+v", what, len(all), all)
			}
		}
	}
	button := func(name string) int {
		t.Helper()
		return find(name, func(it cocoatest.Access) bool { return it.Role == "AXButton" && strings.HasPrefix(it.Label, name) })
	}
	press := func(i int) {
		t.Helper()
		took := false
		onMain(func() { took = cocoatest.PressAccess(view, i) })
		if !took {
			t.Fatal("the press went nowhere")
		}
	}

	time.Sleep(2 * time.Second)
	if n := len(read()); n != 0 {
		t.Errorf("%d things are told with nobody to read them", n)
	}
	app.ForceAccess(true)
	defer app.ForceAccess(false)

	i := button("Help")
	help := read()[i]
	var size cocoatest.Rect
	onMain(func() { size = cocoatest.State(view).Content })
	if help.At.X < size.W-60 || help.At.Y > 20 || help.At.W < 20 || help.At.W > 40 {
		t.Errorf("Help is at %+v of a window of %+v", help.At, size)
	}
	field := find("the message field", func(it cocoatest.Access) bool {
		return it.Role == "AXTextArea" && strings.HasPrefix(it.Label, "Message ")
	})
	text := find("a text", func(it cocoatest.Access) bool { return it.Role == "AXStaticText" })
	took := false
	onMain(func() { took = cocoatest.PressAccess(view, text) })
	if took {
		t.Errorf("a text was pressed: %+v", read()[text])
	}
	field = find("the message field", func(it cocoatest.Access) bool {
		return it.Role == "AXTextArea" && strings.HasPrefix(it.Label, "Message ")
	})
	press(field)
	find("the message field, being typed in", func(it cocoatest.Access) bool {
		return it.Role == "AXTextArea" && it.Focused && strings.HasPrefix(it.Label, "Message ")
	})
	press(button("Preferences"))
	box := func(value string) int {
		t.Helper()
		return find("a box that is "+value, func(it cocoatest.Access) bool {
			return it.Role == "AXCheckBox" && it.Label == "New huddles" && it.Value == value
		})
	}
	press(box("1"))
	box("0")
	press(button("Close"))
	button("New message")

	// a step along a slider is a press a bit further on
	a.Post(func() {
		a.ShowOverlay(popups.NewLightbox(a, richtext.Image{URL: "https://files.slack.com/files-pri/T1-F1/a.png", W: 400, H: 300, Proxy: true}, core.Message{}))
	})
	zoom := func(what string, ok func(percent int) bool) (i, percent int) {
		t.Helper()
		i = find("the zoom "+what, func(it cocoatest.Access) bool {
			n, err := strconv.Atoi(strings.TrimSuffix(it.Value, "%"))
			percent = n
			return err == nil && it.Role == "AXSlider" && it.Label == "Zoom" && ok(n)
		})
		return i, percent
	}
	step := func(i int, up bool) {
		t.Helper()
		took := false
		onMain(func() { took = cocoatest.StepAccess(view, i, up) })
		if !took {
			t.Fatal("the step went nowhere")
		}
	}
	all, _ := zoom("of all of it", func(n int) bool { return n == 100 })
	step(all, true)
	larger, was := zoom("a step up", func(n int) bool { return n > 100 })
	step(larger, false)
	zoom("a step down", func(n int) bool { return n < was })
	press(button("Close"))
	button("New message")

	a.Post(func() { a.Quit() })
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Error("Run didn't return")
	}
}
