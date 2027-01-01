package ui

import (
	"encoding/json"
	"fmt"
	"image"
	"net/url"
	"strings"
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
