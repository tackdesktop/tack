package ui

import (
	"errors"
	"image"
	"net/url"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/ui/composer"
	"github.com/some-du6e/clack/internal/ui/slackc"
)

// An update goes in by itself only where nothing would be lost, and once.
func TestUpdateWhileIdle(t *testing.T) {
	var idle atomic.Int64
	was := systemIdleTime
	systemIdleTime = func() int { return int(idle.Load()) }
	t.Cleanup(func() { systemIdleTime = was })
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(1200, 800), 1)
	a := e.a
	e.until("the client", 10*time.Second, func() bool { return a.Core() != nil && len(a.model().Convs) > 0 })
	type install struct {
		tag    string
		hidden bool
	}
	var did []install
	var refuse error
	busy, quits := false, 0
	a.opts.CheckUpdate = nil
	a.opts.Busy = func() bool { return busy }
	a.opts.InstallUpdateIdle = func(u UpdateInfo, hidden bool) error {
		did = append(did, install{u.Tag, hidden})
		return refuse
	}
	u := &a.update
	u.quit = func() { quits++ }
	ready := func(tag string) { u.info, u.phase = UpdateInfo{Tag: tag}, updReady }
	try := func() {
		t.Helper()
		a.updateIdle()
		for end := time.Now().Add(2 * time.Second); u.phase == updInstalling && quits == 0 && time.Now().Before(end); {
			e.settle(20 * time.Millisecond)
		}
	}
	// what the tests before this one left written goes with their windows
	e.until("their fields to go", 10*time.Second, func() bool { runtime.GC(); return !composer.HalfDone() })
	idle.Store(3600)
	ready("v9.0.0")
	if try(); len(did) != 0 {
		t.Fatal("it restarts without being asked to")
	}
	a.toggleIdleUpdates()
	if !a.prefs.UpdateIdle || !a.idleUpdates() {
		t.Fatal("the preference doesn't turn it on")
	}
	a.prefs.UpdateIdle = false // the watch that turning it on began stays out of what follows
	e.until("the end of that watch", 10*time.Second, func() bool { return !u.idling })
	a.prefs.UpdateIdle, did, quits = true, nil, 0
	ready("v9.0.0")
	a.prefs.UpdateIdleTried = ""

	waits := func(what string, begin, end func()) {
		t.Helper()
		begin()
		why := a.halfDone()
		try()
		if len(did) != 0 || quits != 0 || u.phase != updReady {
			t.Fatalf("it restarts while %s: %v", what, did)
		}
		if what != "somebody is there" && why == "" {
			t.Errorf("nothing says that %s", what)
		}
		end()
		if why := a.halfDone(); why != "" {
			t.Fatalf("after %s: %s", what, why)
		}
	}
	waits("somebody is there", func() { idle.Store(599) }, func() { idle.Store(3600) })
	yes, no := true, false
	waits("in a huddle", func() { huddleOverride = &yes }, func() { huddleOverride = &no })
	t.Cleanup(func() { huddleOverride = nil })
	waits("the service is at work", func() { busy = true }, func() { busy = false })
	waits("a dialog is open", func() { a.openStatusFromShortcut() }, func() {
		for _, o := range a.overlays {
			a.dismissOverlay(o)
		}
		e.settle(300 * time.Millisecond)
	})
	e.openChannel(ids["engenharia-geral"])
	var edit *composer.Composer
	waits("a message is being changed", func() { edit = composer.NewEdit(a, core.Message{Channel: ids["engenharia-geral"], TS: "1.0"}, nil) }, func() {
		runtime.KeepAlive(edit)
		edit = nil // dropped by its view, with neither Save nor Cancel
		runtime.GC()
	})
	field := composer.NewEditor() // the one of a draft in Drafts & sent, say
	field.SetDoc(field.Doc())
	if why := a.halfDone(); why != "" {
		t.Fatalf("nobody wrote in the field: %s", why)
	}
	waits("something is written in a field of a page", func() { field.InsertText("duas horas de texto") }, func() { field.SetDoc(nil) })
	waits("a plugin's dialog is open", func() {
		if err := slackc.SetDocument([]byte(`[{"t":"dialog","k":2,"p":{"open":""},"modal":true,"c":[{"t":"p","k":3,"c":["hello"]}]}]`), nil); err != nil {
			t.Fatal(err)
		}
		e.until("the dialog", 5*time.Second, slackc.ModalOpen)
	}, func() {
		_ = slackc.SetDocument([]byte(`[]`), nil)
		e.until("no dialog", 5*time.Second, func() bool { return !slackc.ModalOpen() })
	})
	hold := make(chan struct{})
	s.FS.SetHook(func(method string, _ url.Values) (any, bool) {
		if method == "chat.postMessage" {
			<-hold
		}
		return nil, false
	})
	waits("a message is on its way", func() {
		go func() {
			_, _ = a.Core().Send(t.Context(), core.SendOpts{Channel: ids["engenharia-geral"], Text: "vai"})
		}()
		e.until("the message", 5*time.Second, func() bool { return len(a.Core().Queued()) > 0 })
	}, func() {
		close(hold)
		e.until("the message went", 5*time.Second, func() bool { return len(a.Core().Queued()) == 0 })
	})

	s.FS.SetHook(func(method string, _ url.Values) (any, bool) {
		if method == "chat.postMessage" {
			return map[string]any{"ok": false, "error": "restricted_action"}, true
		}
		return nil, false
	})
	waits("a message that didn't go is only in the list", func() {
		_, _ = a.Core().Send(t.Context(), core.SendOpts{Channel: ids["engenharia-geral"], Text: "n\u00e3o foi", ClientMsgID: "recusada"})
		e.until("the message", 5*time.Second, func() bool { q := a.Core().Queued(); return len(q) == 1 && q[0].Failed })
	}, func() {
		for _, q := range a.Core().Queued() {
			a.Core().PutBack(q.ClientMsgID, nil, func() {})
		}
	})

	// it doesn't go in: once is enough, and who uses the app sees nothing
	refuse = errors.New("no")
	if try(); len(did) != 1 || quits != 0 || u.phase != updReady {
		t.Errorf("refused: %v, quit %d, phase %v", did, quits, u.phase)
	}
	if a.watchIdle(); u.idling {
		t.Error("the one that failed is tried again")
	}
	a.opts.UpdateDialog = true
	e.until("the question, as it didn't go in by itself", 10*time.Second, func() bool { return u.dialog.open() })
	refuse, did = nil, nil
	ready("v9.0.1")    // with the question still open
	a.windowOut = true // its window was closed
	a.updateIdle()
	e.until("the restart", 2*time.Second, func() bool { return quits == 1 })
	if len(did) != 1 || did[0] != (install{"v9.0.1", true}) || a.prefs.UpdateIdleTried != "v9.0.1" {
		t.Errorf("installed %v, tried %q", did, a.prefs.UpdateIdleTried)
	}
	for _, o := range a.overlays {
		a.dismissOverlay(o)
	}
	ready("v9.0.2")
	idle.Store(0)
	a.watchIdle()
	if e.settle(updateQuiet + time.Second); u.dialog.open() {
		t.Error("it asks about one that goes in by itself")
	}
	u.waitsFrom = u.waitsFrom.Add(-idleAsks) // something has held it since yesterday
	a.Invalidate()
	e.until("the question, after a day", 10*time.Second, func() bool { return u.dialog.open() })
	for _, o := range a.overlays {
		a.dismissOverlay(o)
	}
	ready("v9.0.3") // one a day, and none of them went in
	a.Invalidate()
	e.until("the question about the next", 10*time.Second, func() bool { return u.dialog.open() })
}
