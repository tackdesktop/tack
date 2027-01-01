package composer

import (
	"testing"
	"time"
)

// The GIFs of a message that failed go with it when the list's Retry sends it, and not before.
func TestPutBackGif(t *testing.T) {
	p := newPaneSend(t)
	refuse := func(on bool) {
		f := p.e.slack
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.reply == nil {
			f.reply = map[string]any{}
		}
		delete(f.reply, "chat.postMessage")
		if on {
			f.reply["chat.postMessage"] = map[string]any{"ok": false, "error": "restricted_action"}
		}
	}
	p.c.att.addGif(testGif("a").Selected(true))
	refuse(true)
	p.submit("look")
	p.e.until(15*time.Second, "it back", p.frame, func() bool { return p.c.back != nil && p.c.att.gifCount() == 1 })
	cid := p.c.back.cid
	if _, err := p.c.api.a.Resend(t.Context(), p.c.ch, cid); err == nil {
		t.Fatal("it went")
	}
	for range 10 {
		p.frame()
	}
	if p.c.ed.Empty() || p.c.att.gifCount() != 1 {
		t.Errorf("refused again: %q, %d GIFs", p.c.ed.Doc().Text(), p.c.att.gifCount())
	}
	refuse(false)
	p.c.att.addGif(testGif("b").Selected(true))
	if _, err := p.c.api.a.Resend(t.Context(), p.c.ch, cid); err != nil {
		t.Fatal(err)
	}
	p.e.until(15*time.Second, "the field without it", p.frame, func() bool { return p.c.ed.Empty() && p.c.back == nil })
	if n := p.c.att.gifCount(); n != 1 {
		t.Errorf("%d GIFs: the one that was put there since is the only one", n)
	}
}
