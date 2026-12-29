package ui

import (
	"context"
	"errors"
	"image"
	"os"
	"strings"
	"testing"
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/theme"
	"github.com/some-du6e/clack/internal/ui/theme/pixeltest"
)

// The version beside Help: a click checks, and the answer takes its place for
// a while.
func TestVersionLabel(t *testing.T) {
	was := buildVersion
	buildVersion = "0.9.6"
	t.Cleanup(func() { buildVersion = was })
	f := &fakeUpdater{release: make(chan error, 1)}
	a := updateApp(t, f)
	now := time.Now()
	text := func() string {
		gtx := ttContext(new(op.Ops), image.Pt(800, 40))
		gtx.Now = now
		return a.versionText(gtx)
	}
	click := func() {
		a.update.version.btn.Click()
		gtx := ttContext(new(op.Ops), image.Pt(800, 700))
		gtx.Now = now
		a.layoutVersion(gtx, 400, 750, 40)
	}
	click()
	if a.update.check.checking {
		t.Fatal("checks without being shown")
	}
	a.opts.ShowVersion, a.opts.CheckUpdate = true, func(context.Context) (UpdateInfo, bool, error) { return UpdateInfo{}, false, nil }
	a.update.version = versionLabel{}

	if s := text(); s != "v0.9.6" {
		t.Errorf("says %q", s)
	}
	answer := func(r updateResult, want string) {
		t.Helper()
		click()
		if !a.update.check.checking || text() != updMenuChecking+"…" {
			t.Fatalf("a click doesn't check: %q", text())
		}
		r.manual, r.at = true, now
		a.updateChecked(r)
		if s := text(); s != want {
			t.Errorf("answers %q, want %q", s, want)
		}
		if a.updateBoxShown() != "" {
			t.Error("a message box as well")
		}
		now = now.Add(versionAnswer + time.Second)
		if s := text(); s != "v0.9.6" {
			t.Errorf("still says %q", s)
		}
	}
	answer(updateResult{}, "Up to date")
	answer(updateResult{err: errors.New("offline")}, updRowFailed())
	if _, sub := a.versionHint(now); !strings.Contains(sub, "offline") {
		t.Errorf("the card doesn't say why: %q", sub)
	}
	answer(updateResult{err: ErrUpdatePending, info: UpdateInfo{Tag: "v0.9.7"}}, updRowOnTheWay)

	// one found downloads, even with automatic downloads off, and asks to
	// restart
	a.prefs.NoUpdateDownload = true
	click()
	a.updateChecked(updateResult{manual: true, ok: true, info: UpdateInfo{Tag: "v0.9.7"}, at: now})
	if a.update.phase != updDownloading || !strings.HasPrefix(text(), updMenuDownload) {
		t.Fatalf("phase %v, says %q", a.update.phase, text())
	}
	f.release <- nil
	waitPhase(t, a, updReady)
	if s := text(); s != "v0.9.6" {
		t.Errorf("ready: says %q", s)
	}
	click()
	if !a.update.dialog.open() || f.installs.Load() != 0 {
		t.Error("a click with an update ready doesn't ask")
	}
}

// Out of the way when there is no room.
func TestVersionLabelFits(t *testing.T) {
	a := updateApp(t, &fakeUpdater{release: make(chan error, 1)})
	a.opts.ShowVersion, a.opts.CheckUpdate = true, func(context.Context) (UpdateInfo, bool, error) { return UpdateInfo{}, false, nil }
	a.update.version.btn.Click()
	a.layoutVersion(ttContext(new(op.Ops), image.Pt(800, 40)), 740, 750, 40)
	if a.update.check.checking {
		t.Error("drawn in 10px")
	}
}

// VERSION_SHOTS=<dir> draws the top bar's end with each answer.
func TestVersionLabelShots(t *testing.T) {
	dir := os.Getenv("VERSION_SHOTS")
	if dir == "" {
		t.Skip("VERSION_SHOTS not set")
	}
	was := buildVersion
	buildVersion = "0.9.6"
	t.Cleanup(func() { buildVersion = was })
	i18n.SetLocale("pt-BR", nil)
	defer i18n.SetLocale(i18n.EnUS, nil)
	a := updateApp(t, &fakeUpdater{release: make(chan error, 1)})
	a.opts.ShowVersion, a.opts.CheckUpdate = true, func(context.Context) (UpdateInfo, bool, error) { return UpdateInfo{}, false, nil }
	sz := image.Pt(420, 110)
	win, err := pixeltest.NewWindow(sz.X, sz.Y)
	if err != nil {
		t.Fatal(err)
	}
	defer win.Release()
	a.winSize = sz
	r := &ttRenderer{t: t, a: a, sz: sz, dir: dir, win: win}
	draw := func(name string) {
		w := func(gtx layout.Context) {
			theme.Fill(gtx, image.Rectangle{Max: sz}, a.th.C.Bg)
			a.chrome(gtx, image.Point{}, image.Rect(0, 0, sz.X, 40), 0)
			b := gtx.Dp(26)
			o := op.Offset(image.Pt(sz.X-gtx.Dp(8)-b, 7)).Push(gtx.Ops)
			navHelp{a: a, b: b, org: image.Pt(sz.X-gtx.Dp(8)-b, 7)}.layout(gtx, nil)
			o.Pop()
			end := sz.X - gtx.Dp(8) - b - gtx.Dp(6)
			end -= a.layoutTopNavUpdate(gtx, 0, end, 40)
			a.layoutVersion(gtx, 0, end, 40)
		}
		r.frame(w)
		r.save(name, r.frame(w), sz.Y)
	}
	draw("versao-parada")
	a.prefs.UpdateCheckedAt = time.Now().Add(-20 * time.Minute).Unix()
	a.update.version.pop.open = true
	draw("versao-cartao")
	a.update.version.pop = updatePopover{}
	a.update.check.checking = true
	draw("versao-verificando")
	a.update.check.checking = false
	a.update.check.upToDate, a.update.version.answer = true, true
	draw("versao-tudo-certo")
	a.update.version.answer = false
	a.update.info, a.update.phase = UpdateInfo{Tag: "v0.9.7"}, updReady
	draw("versao-pronta")
}
