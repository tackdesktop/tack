package ui

import (
	"testing"

	"github.com/some-du6e/clack/internal/ui/huddleui"
)

// The huddle's window opens as it was left, after the app was closed too.
func TestHuddleWindowKept(t *testing.T) {
	a, _, _ := fakePrefsApp(t)
	a.opts.ConfigDir = t.TempDir()
	want := huddleui.WindowLayouts{Large: true, Expanded: huddleui.WindowFrame{X: 10, Y: 40, Width: 1300, Height: 800, Placed: true}}
	var host interface {
		HuddleLayouts() huddleui.WindowLayouts
		SetHuddleLayouts(huddleui.WindowLayouts)
	} = a
	host.SetHuddleLayouts(want)
	a.mu.Lock()
	todo := a.pending
	a.pending = nil
	a.mu.Unlock()
	for _, f := range todo {
		f()
	}
	if !a.prefsDirty {
		t.Error("nothing says to save it")
	}
	a.savePrefs()
	a.flushPrefs()
	b, _, _ := fakePrefsApp(t)
	b.opts.ConfigDir = a.opts.ConfigDir
	if b.loadPrefs(); b.HuddleLayouts() != want {
		t.Errorf("after a restart: %+v", b.HuddleLayouts())
	}
}
