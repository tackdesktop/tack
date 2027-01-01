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

// One that is refused is a draft while it is in the field. Sent again with the list's Retry,
// it isn't one anymore, nor in the field, unless it was changed there.
func TestTackRetry(t *testing.T) {
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(1200, 800), 1)
	ch := ids["engenharia-geral"]
	e.openChannel(ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	var refuse atomic.Bool
	s.FS.SetHook(func(m string, _ url.Values) (any, bool) {
		if m == "chat.postMessage" && refuse.Load() {
			return map[string]any{"ok": false, "error": "restricted_action"}, true
		}
		return nil, false
	})
	text := func() string { return strings.TrimSpace(e.channelComposer(ch).DocText()) }
	retry := func(words string) {
		t.Helper()
		svc := e.a.Core()
		for _, q := range svc.Queued() {
			if q.Failed && strings.Contains(q.Text, words) {
				if _, err := svc.Resend(t.Context(), ch, q.ClientMsgID); err != nil {
					t.Fatal(err)
				}
				return
			}
		}
		t.Fatalf("%q isn't in the list", words)
	}
	for _, changed := range []bool{false, true} {
		words := fmt.Sprint("mensagem ", changed)
		refuse.Store(true)
		text()
		e.typeText(words)
		e.press(key.NameReturn, 0)
		e.until("it back in the field", 10*time.Second, func() bool { return text() == words && len(s.FS.KeptDrafts()) == 1 })
		if changed {
			e.typeText(" e mais")
			e.until("it changed", 10*time.Second, func() bool { return text() == words+" e mais" })
		}
		refuse.Store(false)
		retry(words)
		if !changed {
			e.until("the field and the drafts empty", 10*time.Second, func() bool { return text() == "" && len(s.FS.KeptDrafts()) == 0 })
			continue
		}
		e.settle(2 * time.Second)
		if text() != words+" e mais" || len(s.FS.KeptDrafts()) != 1 {
			t.Errorf("what was changed: %q, %d drafts", text(), len(s.FS.KeptDrafts()))
		}
	}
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
