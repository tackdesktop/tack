package composer

import (
	"strings"
	"testing"
	"time"
)

// refuses has the workspace refuse messages, or take them.
func (p *paneSend) refuses(on bool) {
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

// refused sends words, and waits for them to be in the field again.
func (p *paneSend) refused(t *testing.T, words string) (cid string) {
	t.Helper()
	p.refuses(true)
	p.submit(words)
	p.e.until(15*time.Second, "it back", p.frame, func() bool { return p.c.back != nil && !p.c.ed.Empty() })
	p.refuses(false)
	return p.c.back.cid
}

// The conversation was put away meanwhile: another composer has the text, and empties it
// when the list's Retry sends the message. One with something else keeps it.
func TestPutBackInAnotherComposer(t *testing.T) {
	for _, c := range []struct{ more, want string }{{"", ""}, {" and more", "look at this and more"}} {
		p := newPaneSend(t)
		cid, a := p.refused(t, "look at this"), p.c.api.a
		if c.more != "" {
			n := p.c.ed.Doc().Len()
			p.c.ed.SetSelection(n, n)
			p.c.ed.InsertText(c.more)
			p.frame()
		}
		old := p.c
		p.c.Close()
		p.c = New(p.e.h, tChGen, "")
		t.Cleanup(p.c.Close)
		p.frame()
		if p.c == old || p.c.ed.Empty() {
			t.Fatal("the text isn't in the new one")
		}
		if _, err := a.Resend(t.Context(), tChGen, cid); err != nil {
			t.Fatal(err)
		}
		for range 50 {
			p.frame()
			time.Sleep(10 * time.Millisecond)
		}
		if got := strings.TrimSpace(p.c.ed.Doc().Text()); got != c.want {
			t.Errorf("it went, and the field has %q, want %q", got, c.want)
		}
	}
}

// Scheduled from the field, it isn't one that didn't go.
func TestPutBackAndScheduled(t *testing.T) {
	p := newPaneSend(t)
	p.refused(t, "good morning")
	if n := len(p.c.api.a.Queued()); n != 1 {
		t.Fatalf("%d in the queue", n)
	}
	p.c.schedule(time.Now().Add(time.Hour))
	p.e.until(15*time.Second, "nothing in the queue", p.frame, func() bool { return len(p.c.api.a.Queued()) == 0 })
}

// The GIFs of a message that failed go with it when the list's Retry sends it, and not before.
func TestPutBackGif(t *testing.T) {
	p := newPaneSend(t)
	refuse := p.refuses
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
