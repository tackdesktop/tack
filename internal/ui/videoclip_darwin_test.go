//go:build darwin && cgo

package ui

import (
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/app/cocoatest"
	"gioui.org/io/event"

	vclip "github.com/some-du6e/clack/internal/clip"
	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/fakeslack"
	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/imgcache"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/store"
	"github.com/some-du6e/clack/internal/ui/composer"
)

// On a real desktop (CLACK_MACOS_WINDOW_TESTS=1): the window goes to the Dock while the
// screen it is on is recorded, the recorder's panel is over that screen in the meantime,
// and the window is back with the clip. A screen it isn't on leaves it where it is.
func TestMacVideoClip(t *testing.T) {
	if !macWindowTests {
		t.Skip("CLACK_MACOS_WINDOW_TESTS not set")
	}
	if !huddle.VideoClipsSupported() {
		t.Skip("nothing encodes video here")
	}
	t.Setenv("CLACK_HUDDLE_TESTSCREEN", "1")
	t.Setenv("CLACK_HUDDLE_TESTCAM", "640x360")
	oldMic := composer.ClipDevice
	composer.ClipDevice = func() huddle.Device { return huddle.NewToneDevice(440) }
	t.Cleanup(func() { composer.ClipDevice = oldMic })
	fs, err := fakeslack.Start(fakeslack.Small)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fs.Close() })
	home := t.TempDir()
	cache := filepath.Join(home, "cache")
	views := make(chan uintptr, 1)
	var frames atomic.Int64
	a := New(Options{ConfigDir: home, NoRealtime: true, Started: time.Now(), OnWindowEvent: func(e event.Event) {
		switch e := e.(type) {
		case app.AppKitViewEvent:
			if e.View != 0 {
				select {
				case views <- e.View:
				default:
				}
			}
		case app.FrameEvent:
			frames.Add(1)
		}
	}}, imgcache.New(fs.Fetch, "", nil))
	a.Attach(core.New(slack.New(fs.Creds()), store.New(cache)), cache)
	done := make(chan error, 1)
	go func() { done <- a.Run() }()
	var view uintptr
	select {
	case view = <-views:
	case <-time.After(60 * time.Second):
		t.Fatal("no window")
	}
	onUI := func(f func()) {
		t.Helper()
		ran := make(chan struct{})
		a.Post(func() { f(); close(ran) })
		select {
		case <-ran:
		case <-time.After(20 * time.Second):
			t.Fatal("work posted to the UI goroutine didn't run")
		}
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(30 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("timed out waiting for %s", what)
			}
		}
	}
	state := func() (s cocoatest.Window) {
		onMain(func() { s = cocoatest.State(view) })
		return s
	}
	shot := func(name string) {
		if dir := os.Getenv("CLACK_WINDOW_SHOTS"); dir != "" {
			time.Sleep(time.Second)
			_ = exec.Command("screencapture", "-x", filepath.Join(dir, name+".png")).Run()
		}
	}
	until("the window", func() bool { return state().Visible })
	time.Sleep(2 * time.Second)
	here := state()
	t.Logf("on display %d, at %v", here.Display, here.ScreenFrame)
	if here.Display == 0 {
		t.Fatal("it is on no display")
	}

	hud := a.huddles()
	record := func(what string, display uint32) *vclip.VideoRecorder {
		t.Helper()
		onUI(func() { a.RecordVideoClip(func(vclip.VideoFile) {}, func() {}) })
		rec := hud.ClipRecorder()
		if rec == nil {
			t.Fatal("it didn't open")
		}
		until("the camera", rec.Ready)
		shot(what + "-before")
		src := screens(t)[0]
		src.DisplayID = strconv.Itoa(int(display))
		onUI(func() { rec.Pick(&src); rec.Start() })
		until("the recording", func() bool { return rec.Elapsed() > time.Second })
		return rec
	}

	rec := record("here", here.Display)
	until("the window in the Dock", func() bool { return state().Miniaturized })
	until("the panel", func() bool { return !hud.ClipPanelAt().Empty() })
	scr := screens(t)[0].Bounds
	if at := hud.ClipPanelAt(); !at.In(scr) || at.Min.Y < scr.Min.Y+scr.Dy()/2 {
		t.Errorf("the panel is at %v on a screen of %v", at, scr)
	}
	shot("here-recording")
	s := state()
	t.Logf("in the Dock: visible %v, shows %v, %d frames", s.Visible, s.OcclusionVisible, frames.Load())
	rec.Stop()
	until("the clip", func() bool { _, ok := rec.File(); return ok })
	drawn := frames.Load()
	until("the window back", func() bool { s := state(); return s.Visible && !s.Miniaturized })
	until("a frame once it is back", func() bool { return frames.Load() > drawn })
	for range 6 {
		s := state()
		t.Logf("back: visible %v, shows %v, %d frames", s.Visible, s.OcclusionVisible, frames.Load()-drawn)
		time.Sleep(500 * time.Millisecond)
	}
	until("the panel gone", func() bool { return hud.ClipPanelAt() == image.Rectangle{} })
	shot("here-after")
	onUI(a.CloseVideoClip)
	until("the recorder closed", func() bool { return !hud.ClipOpen() })

	rec = record("elsewhere", here.Display+1)
	time.Sleep(2 * time.Second)
	if state().Miniaturized {
		t.Error("the window left a screen that isn't being recorded")
	}
	until("the panel", func() bool { return !hud.ClipPanelAt().Empty() })
	// closed in the middle of it, nothing stays
	onUI(a.CloseVideoClip)
	until("the recorder closed", func() bool { return !hud.ClipOpen() && rec.State() == vclip.Closed })
	if s := state(); s.Miniaturized || !s.Visible {
		t.Errorf("the window after it: %+v", s)
	}
	onMain(func() { cocoatest.KeyEquivalent("q", cocoatest.Cmd) })
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		t.Fatal("⌘Q didn't end Run")
	}
}

func screens(t *testing.T) []huddle.ShareSource {
	t.Helper()
	s, err := huddle.ListShareSources(huddle.ShareScreen)
	if err != nil || len(s) == 0 {
		t.Fatalf("no screens: %v", err)
	}
	return s
}
