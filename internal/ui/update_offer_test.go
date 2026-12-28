package ui

import (
	"image"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/op"

	"github.com/some-du6e/clack/internal/ui/composer"
)

// With Options.UpdateDialog a downloaded update asks for the restart by
// itself, once per release, and never over what the viewer is doing.
func TestUpdateOffered(t *testing.T) {
	f := &fakeUpdater{release: make(chan error, 1)}
	a := updateApp(t, f)
	var r input.Router
	now := time.Now()
	frame := func() (wake time.Time) {
		var ops op.Ops
		gtx := ttContext(&ops, image.Pt(760, 420))
		gtx.Now, gtx.Source = now, r.Source()
		a.offerUpdate(gtx)
		for _, o := range a.overlays {
			if !o.Dismissed() {
				o.Layout(gtx)
			}
		}
		r.Frame(&ops)
		wake, _ = r.WakeupTime()
		return wake
	}
	open := func() bool { return a.update.dialog.open() }
	ready := func(tag string) {
		a.updateFound(UpdateInfo{Tag: tag}, false)
		f.release <- nil
		waitPhase(t, a, updReady)
	}
	ready("v0.2.0")
	if frame(); open() {
		t.Fatal("the dialog came up unasked for")
	}
	a.opts.UpdateDialog = true
	on := true
	huddleOverride = &on
	defer func() { huddleOverride = nil }()
	if frame(); open() {
		t.Fatal("the dialog came up in a huddle")
	}
	huddleOverride = nil

	// typing, then nothing for a while
	ed := composer.NewEditor()
	edit := func() {
		var ops op.Ops
		gtx := ttContext(&ops, image.Pt(200, 50))
		gtx.Now, gtx.Source = now, r.Source()
		for {
			if _, ok := ed.Update(gtx); !ok {
				break
			}
		}
		ed.Layout(gtx, composer.EditorStyle{Shaper: a.th.Shaper})
		gtx.Execute(key.FocusCmd{Tag: ed})
		r.Frame(&ops)
	}
	edit()
	edit()
	r.Queue(key.EditEvent{Text: "x"})
	edit()
	if !composer.TypedAt().Equal(time.Unix(0, now.UnixNano())) {
		t.Fatalf("typed at %v, now %v", composer.TypedAt(), now)
	}
	r.WakeupTime() // the caret's blink
	now = now.Add(time.Second)
	if at := frame(); open() || !at.Equal(composer.TypedAt().Add(updateQuiet)) {
		t.Fatalf("open %v while typing, looks again %v after it", open(), at.Sub(composer.TypedAt()))
	}
	now = now.Add(updateQuiet)
	if frame(); !open() {
		t.Fatal("no dialog once the typing stopped")
	}
	for range 3 { // Enter goes to nothing: nobody asked for this dialog
		r.Queue(key.Event{Name: key.NameReturn, State: key.Press}, key.Event{Name: key.NameReturn, State: key.Release})
		frame()
	}
	if f.installs.Load() != 0 || a.update.phase != updReady || !open() {
		t.Fatalf("Enter: %d installs, phase %d, open %v", f.installs.Load(), a.update.phase, open())
	}
	a.update.dialog.modal.Dismiss()
	a.overlays = nil
	if frame(); open() {
		t.Error("asked again after Not Now")
	}
	ready("v0.3.0")
	if frame(); !open() {
		t.Error("the next release doesn't ask")
	}
}

// The check at launch runs however recent the last one, except while GitHub
// limits them.
func TestUpdateCheckedAtLaunch(t *testing.T) {
	a := updateApp(t, &fakeUpdater{})
	now := time.Now()
	a.prefs.UpdateCheckedAt = now.Add(-time.Minute).Unix()
	if s := a.updateSchedule(); s.dueAtLaunch(now) {
		t.Error("checked a minute after the last one")
	}
	a.opts.UpdateDialog = true
	s := a.updateSchedule()
	if !s.dueAtLaunch(now) || s.due(now) {
		t.Errorf("at launch %v, later %v", s.dueAtLaunch(now), s.due(now))
	}
	a.prefs.UpdateLimitedUntil = now.Add(time.Hour).Unix()
	if s := a.updateSchedule(); s.dueAtLaunch(now) {
		t.Error("checked while limited")
	}
}
