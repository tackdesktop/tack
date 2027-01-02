package composer

import (
	"context"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/fakeslack"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// behindEnv is a workspace with a conversation's field in front.
type behindEnv struct {
	t   *testing.T
	app *core.App
	fs  *fakeslack.Server
	c   *Composer
}

func newBehindEnv(t *testing.T) *behindEnv {
	t.Helper()
	app, fs := fakeslackApp(t)
	if _, err := app.Drafts(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, d := range fs.LiveDrafts() {
		if err := app.DeleteDraft(context.Background(), d.ID); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { ForgetCore(app) })
	return &behindEnv{t: t, app: app, fs: fs}
}

func (e *behindEnv) open() {
	e.c = New(&slickHost{app: e.app, th: theme.New(false)}, tChGen, "")
	e.c.maybeRestoreServerDraft()
}

func (e *behindEnv) write(s string) {
	e.c.ed.InsertText(s)
	e.c.changed()
}

func (e *behindEnv) has() string { return strings.TrimSpace(e.c.DocText()) }

// saved are the drafts the workspace has.
func (e *behindEnv) saved() string {
	var out []string
	for _, d := range e.fs.LiveDrafts() {
		_, s, _ := strings.Cut(string(d.Blocks), `"text":"`)
		s, _, _ = strings.Cut(s, `"`)
		out = append(out, strings.TrimSpace(s))
	}
	return strings.Join(out, "|")
}

func (e *behindEnv) until(what string, f func() bool) {
	e.t.Helper()
	for end := time.Now().Add(15 * time.Second); !f(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			e.t.Fatalf("timed out waiting for %s: saved %q", what, e.saved())
		}
		runRestores()
	}
}

func syncsAfter(t *testing.T, d time.Duration) {
	old := draftSyncDelay
	draftSyncDelay = d
	t.Cleanup(func() { draftSyncDelay = old })
}

// The last words before another workspace comes in front are saved, in the same draft; what
// is written in it meanwhile on another device is what is there afterwards.
func TestBehindSavesTheLastWords(t *testing.T) {
	syncsAfter(t, 20*time.Millisecond)
	e := newBehindEnv(t)
	e.open()
	e.write("chego em ")
	e.until("the first words", func() bool { return e.saved() == "chego em" })
	draftSyncDelay = time.Hour
	e.write("cinco minutos")
	Behind(e.app)
	e.until("the last ones", func() bool { return e.saved() == "chego em cinco minutos" })
	e.until("it to go from here", func() bool { return loadDraft(tChGen, "") == nil && attachedDraftID(draftKey(tChGen, "")) == "" })
	if _, err := e.app.SaveDraft(context.Background(), core.DraftOpts{ID: e.fs.LiveDrafts()[0].ID, Channel: tChGen, Text: "chego em dez"}); err != nil {
		t.Fatal(err)
	}
	e.open()
	if e.has() != "chego em dez" {
		t.Errorf("the field has %q", e.has())
	}
	e.write("!")
	Behind(e.app)
	e.until("one draft", func() bool { s := e.saved(); return s == "chego em dez!" || s == "!chego em dez" })
}

// What Slack refused is here when the workspace is in front again, and is saved then.
func TestBehindKeepsWhatWasRefused(t *testing.T) {
	syncsAfter(t, time.Hour)
	e := newBehindEnv(t)
	var refused atomic.Int32
	e.fs.SetHook(func(method string, _ url.Values) (any, bool) {
		if method != "drafts.create" {
			return nil, false
		}
		refused.Add(1)
		return map[string]any{"ok": false, "error": "cannot_post"}, true
	})
	e.open()
	e.write("sem rede")
	Behind(e.app)
	e.until("the refusal", func() bool { _, dirty := draftKeyBusy(draftKey(tChGen, "")); return refused.Load() > 0 && dirty })
	e.fs.SetHook(nil)
	draftSyncDelay = 20 * time.Millisecond
	e.open()
	if e.has() != "sem rede" {
		t.Fatalf("the field has %q", e.has())
	}
	e.until("it", func() bool { return e.saved() == "sem rede" })
}

// A conversation that is in two workspaces (a shared channel has one id) has a draft in
// each, also with the first one's still on its way.
func TestBehindSharedConversation(t *testing.T) {
	syncsAfter(t, time.Hour)
	a, b := newBehindEnv(t), newBehindEnv(t)
	arrived, let := make(chan struct{}), make(chan struct{})
	var once atomic.Bool
	a.fs.SetHook(func(method string, _ url.Values) (any, bool) {
		if method == "drafts.create" && once.CompareAndSwap(false, true) {
			close(arrived)
			<-let
		}
		return nil, false
	})
	a.open()
	a.write("para a empresa")
	Behind(a.app)
	<-arrived
	b.open()
	if b.has() != "" {
		t.Errorf("the other workspace's field has %q", b.has())
	}
	b.write("para o parceiro")
	Behind(b.app)
	close(let)
	a.until("the first's", func() bool { return a.saved() == "para a empresa" })
	b.until("the second's", func() bool { return b.saved() == "para o parceiro" })
	for range 2 {
		a.open()
		if a.has() != "para a empresa" {
			t.Errorf("the first has %q", a.has())
		}
		Behind(a.app)
		b.open()
		if b.has() != "para o parceiro" {
			t.Errorf("the second has %q", b.has())
		}
		Behind(b.app)
	}
	if a.saved() != "para a empresa" || b.saved() != "para o parceiro" {
		t.Errorf("saved %q and %q", a.saved(), b.saved())
	}
}

// What was just written is saved as the app closes, which doesn't wait for long for a
// workspace that doesn't answer.
func TestQuitSavesTheLastWords(t *testing.T) {
	syncsAfter(t, time.Hour)
	e := newBehindEnv(t)
	e.open()
	e.write("até segunda")
	Quit(nil, 10*time.Second)
	if e.saved() != "até segunda" {
		t.Errorf("saved %q", e.saved())
	}
	let := make(chan struct{})
	defer close(let)
	e.fs.SetHook(func(method string, _ url.Values) (any, bool) {
		if method == "drafts.update" {
			<-let
		}
		return nil, false
	})
	e.open()
	e.write("!")
	began := time.Now()
	Quit(nil, 100*time.Millisecond)
	if d := time.Since(began); d > 3*time.Second {
		t.Errorf("it took %v to close", d)
	}
}

// A session that ends closes its fields, not the one of another's huddle.
func TestQuitOfOneSession(t *testing.T) {
	syncsAfter(t, time.Hour)
	a, b := newBehindEnv(t), newBehindEnv(t)
	a.open()
	a.write("na chamada")
	b.c = New(&slickHost{app: b.app, th: theme.New(false)}, "C0FAKE00002", "")
	b.write("até segunda")
	Quit(b.app, 10*time.Second)
	if b.saved() != "até segunda" || !b.c.closed {
		t.Errorf("its own: saved %q, closed %t", b.saved(), b.c.closed)
	}
	if a.c.closed || liveComposer(a.c.key()) != a.c {
		t.Error("the other's field was closed")
	}
}

// What a dialog of the field does is done to the field there is, when its workspace went
// behind and came back with it open: Custom time sends what is there, and a link goes in it.
func TestDialogOfAClosedField(t *testing.T) {
	syncsAfter(t, 20*time.Millisecond)
	away := func(e *behindEnv) *Composer {
		was := e.c
		Behind(e.app)
		e.until("it to go from here", func() bool { return loadDraft(tChGen, "") == nil })
		e.open()
		return was
	}
	t.Run("custom time", func(t *testing.T) {
		e := newBehindEnv(t)
		e.open()
		e.write("reunião às dez")
		e.until("it", func() bool { return e.saved() == "reunião às dez" })
		away(e).schedule(time.Now().Add(time.Hour))
		if e.has() != "" {
			t.Errorf("scheduled, and it is in the field still: %q", e.has())
		}
		e.until("it to be scheduled", func() bool {
			ds := e.fs.LiveDrafts()
			return len(ds) == 1 && ds[0].DateScheduled > 0
		})
	})
	// the workspace is back at another conversation
	nowhere := func(e *behindEnv) *Composer {
		was := e.c
		Behind(e.app)
		e.until("it to go from here", func() bool { return loadDraft(tChGen, "") == nil })
		return was
	}
	t.Run("custom time, with no field", func(t *testing.T) {
		e := newBehindEnv(t)
		e.open()
		e.write("reunião às dez")
		e.until("it", func() bool { return e.saved() == "reunião às dez" })
		nowhere(e).schedule(time.Now().Add(time.Hour))
		e.until("it to be scheduled", func() bool {
			ds := e.fs.LiveDrafts()
			return len(ds) == 1 && ds[0].DateScheduled > 0
		})
		if e.open(); e.has() != "" {
			t.Errorf("scheduled, and it is in the field still: %q", e.has())
		}
	})
	t.Run("a link, with no field", func(t *testing.T) {
		e := newBehindEnv(t)
		e.open()
		e.write("veja isto hoje")
		e.until("it", func() bool { return e.saved() != "" })
		var d *crLinkDlg
		linkDialogTap = func(x *crLinkDlg) { d = x }
		defer func() { linkDialogTap = nil }()
		e.c.openLinkForm(linkForm{lo: 5, hi: 9, text: "isto", editable: true})
		nowhere(e)
		d.text.SetText("a pauta")
		d.link.SetText("https://example.com/pauta")
		d.save()
		e.until("it to be saved", func() bool {
			ds := e.fs.LiveDrafts()
			return len(ds) == 1 && strings.Contains(string(ds[0].Blocks), "example.com/pauta")
		})
		if e.open(); e.has() != "veja a pauta hoje" || e.c.ed.Doc().rangeLink(5, 12) != "https://example.com/pauta" {
			t.Errorf("the field has %q", e.has())
		}
	})
	t.Run("a link, and away again at once", func(t *testing.T) {
		e := newBehindEnv(t)
		e.open()
		e.write("veja isto hoje")
		e.until("it", func() bool { return e.saved() != "" })
		var d *crLinkDlg
		linkDialogTap = func(x *crLinkDlg) { d = x }
		defer func() { linkDialogTap = nil }()
		e.c.openLinkForm(linkForm{lo: 5, hi: 9, text: "isto", editable: true})
		nowhere(e)
		syncsAfter(t, 300*time.Millisecond)
		d.text.SetText("a pauta")
		d.link.SetText("https://example.com/pauta")
		d.save()
		Behind(e.app)
		linked := func() (n int) {
			for _, d := range e.fs.LiveDrafts() {
				if strings.Contains(string(d.Blocks), "example.com/pauta") {
					n++
				}
			}
			return n
		}
		e.until("it to be saved", func() bool { return linked() > 0 })
		for end := time.Now().Add(600 * time.Millisecond); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			runRestores()
		}
		if n := len(e.fs.LiveDrafts()); n != 1 || linked() != 1 {
			t.Errorf("%d drafts of it, %d with the link", n, linked())
		}
	})
	t.Run("a link in a message being changed", func(t *testing.T) {
		e := newBehindEnv(t)
		h := &slickHost{app: e.app, th: theme.New(false)}
		m := core.Message{Channel: tChGen, TS: "1700000000.000100", User: e.app.Self().ID, Text: "veja isto hoje"}
		was := NewEdit(h, m, func() {})
		var d *crLinkDlg
		linkDialogTap = func(x *crLinkDlg) { d = x }
		defer func() { linkDialogTap = nil }()
		was.openLinkForm(linkForm{lo: 5, hi: 9, text: "isto", editable: true})
		Behind(e.app)
		now := NewEdit(h, m, func() {})
		defer now.Close()
		d.text.SetText("a pauta")
		d.link.SetText("https://example.com/pauta")
		d.save()
		if got := strings.TrimSpace(now.DocText()); got != "veja a pauta hoje" {
			t.Errorf("the message has %q", got)
		}
	})
	for _, c := range []struct{ name, since, want string }{
		{"a link", "", "veja a pauta hoje"},
		{"a link in what was written on since", "ah, ", "ah, veja a pauta hoje"},
		{"a link to what isn't there", "-", "outra coisa a pauta"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newBehindEnv(t)
			e.open()
			e.write("veja isto hoje")
			e.until("it", func() bool { return e.saved() != "" })
			was := away(e)
			switch c.since {
			case "":
			case "-":
				e.c.ed.SetDoc(NewDoc())
				e.write("outra coisa ")
			default:
				e.c.ed.SetSelection(0, 0)
				e.write(c.since)
			}
			var d *crLinkDlg
			linkDialogTap = func(x *crLinkDlg) { d = x }
			defer func() { linkDialogTap = nil }()
			was.openLinkForm(linkForm{lo: 5, hi: 9, text: "isto", editable: true})
			d.text.SetText("a pauta")
			d.link.SetText("https://example.com/pauta")
			d.save()
			if e.has() != c.want {
				t.Errorf("the field has %q, want %q", e.has(), c.want)
			}
			at := strings.Index(c.want, "a pauta")
			if at = len([]rune(c.want[:at])); e.c.ed.Doc().rangeLink(at, at+7) != "https://example.com/pauta" {
				t.Error("the link isn't on its text")
			}
		})
	}
}
