package ui

import (
	"encoding/json"
	"fmt"
	"image"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gioui.org/io/key"

	"github.com/some-du6e/clack/internal/demo"
)

// A message that was on its way when the app closed isn't in the field until it is known
// that it didn't arrive: Enter would send it twice.
func TestTackUnsent(t *testing.T) {
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(1200, 800), 1)
	ch := ids["engenharia-geral"]
	blocks := func(text string) string {
		return `[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"` + text + `"}]}]}]`
	}
	back := func(text string) {
		t.Helper()
		raw := fmt.Sprintf(`{"prefs":{},"drafts":[{"blocks":%s,"destinations":[{"channel_id":"%s"}],"going":"way-1"}]}`, blocks(text), ch)
		if err := s.World.Restore([]byte(raw)); err != nil {
			t.Fatal(err)
		}
		if n := len(s.World.Unsent()); n != 1 {
			t.Fatalf("%d in doubt", n)
		}
	}
	e.openChannel(ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	text := func() string { return e.channelComposer(ch).DocText() }
	drafts := func() (out []string) {
		for _, d := range s.FS.KeptDrafts() {
			out = append(out, string(d.Blocks))
		}
		return out
	}

	back("chegou, sim")
	e.settle(time.Second)
	if text() != "" || len(drafts()) != 0 {
		t.Errorf("in doubt: the field says %q, drafts %v", text(), drafts())
	}
	s.World.UnsentKnown(s.World.Unsent()[0], true)
	e.settle(time.Second)
	if text() != "" || len(drafts()) != 0 {
		t.Errorf("it arrived: the field says %q, drafts %v", text(), drafts())
	}

	back("ficou pelo caminho")
	s.World.UnsentKnown(s.World.Unsent()[0], false)
	e.until("it in the field", 10*time.Second, func() bool { return strings.TrimSpace(text()) == "ficou pelo caminho" })
	e.typeText(", de novo")
	e.until("what was written since is its draft", 10*time.Second, func() bool {
		ds := drafts()
		return len(ds) == 1 && strings.Contains(ds[0], "de novo")
	})

	// one that is refused goes back to the field, and is a draft there too
	s.FS.SetHook(func(m string, _ url.Values) (any, bool) {
		if m == "chat.postMessage" {
			return map[string]any{"ok": false, "error": "restricted_action"}, true
		}
		return nil, false
	})
	e.press(key.NameReturn, 0)
	e.until("it back in the field", 10*time.Second, func() bool { return strings.Contains(text(), "de novo") })
	e.until("a draft of it", 10*time.Second, func() bool {
		ds := drafts()
		return len(ds) == 1 && json.Valid([]byte(ds[0])) && strings.Contains(ds[0], "de novo")
	})
}

// refusing is a window whose workspace refuses messages while it is told to.
type refusing struct {
	*testing.T
	e      *perfEnv
	s      *demo.Session
	ch     string
	refuse atomic.Bool
}

func refuses(t *testing.T) *refusing {
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(1200, 800), 1)
	r := &refusing{T: t, e: e, s: s, ch: ids["engenharia-geral"]}
	e.openChannel(r.ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(r.ch) > 0 })
	s.FS.SetHook(func(m string, _ url.Values) (any, bool) {
		if m == "chat.postMessage" && r.refuse.Load() {
			return map[string]any{"ok": false, "error": "restricted_action"}, true
		}
		return nil, false
	})
	r.text()
	return r
}

func (r *refusing) text() string { return strings.TrimSpace(r.e.channelComposer(r.ch).DocText()) }

// sends sends words, which are refused, and waits for them to be in the field again.
func (r *refusing) sends(words string) {
	r.Helper()
	r.refuse.Store(true)
	r.e.typeText(words)
	r.e.press(key.NameReturn, 0)
	r.e.until("it back in the field", 10*time.Second, func() bool { return r.text() != "" && len(r.s.FS.KeptDrafts()) == 1 })
	r.refuse.Store(false)
}

// retries sends the one that failed again, as the list's Retry.
func (r *refusing) retries() error {
	r.Helper()
	for _, q := range r.e.a.Core().Queued() {
		if q.Failed {
			_, err := r.e.a.Core().Resend(r.Context(), r.ch, q.ClientMsgID)
			return err
		}
	}
	r.Fatal("it isn't in the list")
	return nil
}

// One that is refused is a draft while it is in the field. Once it arrived, sent again with
// the list's Retry, it isn't one anymore, nor in the field.
func TestTackRetry(t *testing.T) {
	for _, words := range []string{"uma mensagem", "feito :tada: ", "veja https://example.com/a agora", "*forte* e `codigo`"} {
		r := refuses(t)
		r.sends(words)
		r.e.typeText("x") // and back as it was
		r.e.key(key.NameDeleteBackward, 0)
		r.refuse.Store(true)
		if r.retries() == nil {
			t.Fatal("it went")
		}
		was := r.text()
		r.e.settle(2 * time.Second)
		if r.text() != was || was == "" || len(r.s.FS.KeptDrafts()) != 1 {
			t.Errorf("%q is refused again: the field has %q, %d drafts", words, r.text(), len(r.s.FS.KeptDrafts()))
		}
		r.refuse.Store(false)
		if err := r.retries(); err != nil {
			t.Fatal(err)
		}
		r.e.until("the field and the drafts empty", 10*time.Second, func() bool { return r.text() == "" && len(r.s.FS.KeptDrafts()) == 0 })
	}
}

// What was put in the field since stays there, and is a draft.
func TestTackRetryAndMore(t *testing.T) {
	r := refuses(t)
	r.sends("uma mensagem")
	r.e.typeText(" e mais")
	r.e.until("it changed", 10*time.Second, func() bool { return r.text() == "uma mensagem e mais" })
	if err := r.retries(); err != nil {
		t.Fatal(err)
	}
	r.e.settle(2 * time.Second)
	if r.text() != "uma mensagem e mais" || len(r.s.FS.KeptDrafts()) != 1 {
		t.Errorf("what was changed: %q, %d drafts", r.text(), len(r.s.FS.KeptDrafts()))
	}

	r = refuses(t)
	r.sends("segue o arquivo")
	box := r.e.channelComposer(r.ch)
	box.AttachFile("notas.txt", []byte("as notas"))
	draft := func(text string) bool {
		ds := r.s.FS.KeptDrafts()
		return len(ds) == 1 && len(ds[0].FileIDs) == 1 && strings.Contains(string(ds[0].Blocks), "segue o arquivo") == (text != "")
	}
	r.e.until("the file in the draft", 20*time.Second, func() bool { r.e.frame(); return draft("segue o arquivo") })
	if err := r.retries(); err != nil {
		t.Fatal(err)
	}
	r.e.until("only the file in the field and in the draft", 10*time.Second, func() bool { return r.text() == "" && draft("") })
	if n := box.Attached(); n != 1 {
		t.Errorf("%d files in the field", n)
	}
}

// Emptied by hand, or sent from the field as another message, it isn't there anymore.
func TestTackRefusedLeavesTheField(t *testing.T) {
	r := refuses(t)
	queued := func() (n, back int) {
		for _, q := range r.e.a.Core().Queued() {
			if n++; q.Back {
				back++
			}
		}
		return n, back
	}
	r.sends("uma mensagem")
	if n, back := queued(); n != 1 || back != 1 {
		t.Errorf("in the field: %d, %d", n, back)
	}
	for range "uma mensagem" {
		r.e.key(key.NameDeleteBackward, 0)
	}
	r.e.until("the field empty", 10*time.Second, func() bool { return r.text() == "" })
	if n, back := queued(); n != 1 || back != 0 {
		t.Errorf("emptied by hand: %d, %d", n, back)
	}
	r.e.a.Core().DiscardPending(r.ch, r.e.a.Core().Queued()[0].ClientMsgID)
	r.e.until("no draft", 10*time.Second, func() bool { r.e.frame(); return len(r.s.FS.KeptDrafts()) == 0 })
	r.sends("outra")
	r.e.press(key.NameReturn, 0)
	r.e.until("it went", 10*time.Second, func() bool { r.e.frame(); n, _ := queued(); return n == 0 && r.text() == "" })
}

// With something else in the field when it is refused, it stays in the list, and the client
// says so to who keeps it.
func TestTackRefusedWhileWriting(t *testing.T) {
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(1200, 800), 1)
	ch := ids["engenharia-geral"]
	e.openChannel(ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	hold := make(chan struct{})
	s.FS.SetHook(func(m string, _ url.Values) (any, bool) {
		if m == "chat.postMessage" {
			<-hold
			return map[string]any{"ok": false, "error": "restricted_action"}, true
		}
		return nil, false
	})
	text := func() string { return strings.TrimSpace(e.channelComposer(ch).DocText()) }
	text()
	for _, w := range []string{"primeira", "segunda"} {
		e.typeText(w)
		e.press(key.NameReturn, 0)
		e.until("it on its way", 10*time.Second, func() bool { return text() == "" })
	}
	e.typeText("outra coisa")
	e.until("something else in the field", 10*time.Second, func() bool { return text() == "outra coisa" })
	close(hold)
	svc := e.a.Core()
	e.until("both refused", 20*time.Second, func() bool {
		n := 0
		for _, q := range svc.Queued() {
			if q.Failed && !q.Back {
				n++
			}
		}
		return n == 2
	})
	if text() != "outra coisa" {
		t.Errorf("the field says %q", text())
	}
}
