package composer

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/slack"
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
	p.e.until(15*time.Second, "it back", p.frame, func() bool { return p.c.one.back != nil && !p.c.ed.Empty() })
	p.refuses(false)
	return p.c.one.back.cid
}

// The conversation was put away meanwhile: another composer has the text, and empties it
// when the list's Retry sends the message. One with something else keeps it.
func TestPutBackInAnotherComposer(t *testing.T) {
	for _, c := range []struct{ more, want string }{{"", ""}, {" and more", "look at this and more"}} {
		t.Run(c.want, func(t *testing.T) { // each with its workspace, the other's closed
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
		})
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

// A message goes with its files at the time it is scheduled for, and with what it answers, its
// words or none; refused, all of it is in the field again.
func TestScheduleWithFiles(t *testing.T) {
	for _, words := range []string{"at nine", ""} {
		p := newPaneSend(t)
		a := p.c
		a.api.a.NotSlack = true // where a message can be answered with a quote
		a.Quote(core.Message{TS: "1700000000.000100", Username: "Ana", Text: "what"})
		if words != "" {
			a.ed.InsertText(words)
		}
		for _, name := range []string{"one.txt", "two.txt"} {
			if !a.att.add(name, []byte(name)) {
				t.Fatal("no file")
			}
		}
		f := p.e.slack
		f.mu.Lock()
		if f.reply == nil {
			f.reply = map[string]any{}
		}
		f.reply["drafts.create"] = map[string]any{"ok": false, "error": "restricted_action"}
		f.mu.Unlock()
		a.schedule(time.Now().Add(time.Hour))
		if a.att.Len() != 0 || a.att.answer() != nil || !a.ed.Empty() {
			t.Fatalf("the field still has %d files and %q", a.att.Len(), wrote(a))
		}
		p.e.until(15*time.Second, "it back", p.frame, func() bool { return a.att.Len() == 2 })
		if a.att.answer() == nil || wrote(a) != words {
			t.Errorf("refused, the field has %q, answering %v", wrote(a), a.att.answer())
		}

		f.mu.Lock()
		delete(f.reply, "drafts.create")
		f.mu.Unlock()
		n := len(f.called("drafts.update"))
		a.schedule(time.Now().Add(time.Hour))
		p.e.until(15*time.Second, "it scheduled", p.frame, func() bool { return len(f.called("drafts.update")) > n })
		sent := f.called("drafts.update")[n]
		var ids []string
		_ = json.Unmarshal([]byte(sent.Get("file_ids")), &ids)
		if len(ids) != 2 || sent.Get("date_scheduled") == "" {
			t.Errorf("scheduled with the files %v: %v", ids, sent)
		}
		ts, rest := slack.CutQuote([]byte(sent.Get("blocks")))
		if ts != "1700000000.000100" || strings.Contains(string(rest), "at nine") != (words != "") || words == "" && len(rest) != 0 {
			t.Errorf("scheduled with the blocks %s", sent.Get("blocks"))
		}
		p.turns(20)
		if a.att.Len() != 0 {
			t.Errorf("scheduled, and the field has %d files", a.att.Len())
		}
	}
}

// The GIFs of a message that failed go with it when the list's Retry sends it, and not before.
func TestPutBackGif(t *testing.T) {
	p := newPaneSend(t)
	refuse := p.refuses
	p.c.att.addGif(testGif("a").Selected(true))
	refuse(true)
	p.submit("look")
	p.e.until(15*time.Second, "it back", p.frame, func() bool { return p.c.one.back != nil && p.c.att.gifCount() == 1 })
	cid := p.c.one.back.cid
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
	p.e.until(15*time.Second, "the field without it", p.frame, func() bool { return p.c.ed.Empty() && p.c.one.back == nil })
	if n := p.c.att.gifCount(); n != 1 {
		t.Errorf("%d GIFs: the one that was put there since is the only one", n)
	}
}

func (p *paneSend) turns(n int) {
	for range n {
		p.frame()
		time.Sleep(10 * time.Millisecond)
	}
}

func (p *paneSend) holds() string { return strings.TrimSpace(p.c.ed.Doc().Text()) }

// again sends cid again as the list's Retry does, and during runs while it is on its way.
func (p *paneSend) again(t *testing.T, cid string, during func()) {
	t.Helper()
	a := p.c.api.a
	p.e.slack.mu.Lock() // the workspace doesn't answer
	res := make(chan error, 1)
	go func() { _, err := a.Resend(t.Context(), tChGen, cid); res <- err }()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if q := a.Queued(); len(q) == 1 && !q[0].Failed {
			break
		}
		if time.Now().After(end) {
			p.e.slack.mu.Unlock()
			t.Fatal("it isn't on its way")
		}
	}
	during()
	p.e.slack.mu.Unlock()
	if err := <-res; err != nil {
		t.Fatal(err)
	}
	p.turns(50)
}

// The composer became another one while the message was on its way again.
func TestPutBackInAnotherWhileItGoes(t *testing.T) {
	p := newPaneSend(t)
	p.again(t, p.refused(t, "look at this"), func() {
		p.c.Close()
		p.c = New(p.e.h, tChGen, "")
		t.Cleanup(p.c.Close)
		p.frame()
		if p.holds() != "look at this" {
			t.Errorf("the new one has %q", p.holds())
		}
	})
	if p.holds() != "" {
		t.Errorf("it went, and the field has %q", p.holds())
	}
}

// Two composers of a conversation are open, and both have it.
func TestPutBackInTwo(t *testing.T) {
	p := newPaneSend(t)
	cid := p.refused(t, "look at this")
	first := p.c
	first.saveDraft()
	p.c = New(p.e.h, tChGen, "")
	t.Cleanup(p.c.Close)
	p.turns(5)
	second := p.c
	p.again(t, cid, func() {})
	for i, c := range []*Composer{first, second} {
		p.c = c
		p.turns(5)
		if p.holds() != "" {
			t.Errorf("it went, and field %d has %q", i, p.holds())
		}
	}
}

// Another composer has the words and the GIF.
func TestPutBackGifInAnother(t *testing.T) {
	p := newPaneSend(t)
	p.c.att.addGif(testGif("a").Selected(true))
	cid := p.refused(t, "look")
	p.turns(5)
	p.c.Close()
	p.c = New(p.e.h, tChGen, "")
	t.Cleanup(p.c.Close)
	p.turns(5)
	if p.holds() != "look" || p.c.att.gifCount() != 1 {
		t.Fatalf("the new one has %q and %d GIFs", p.holds(), p.c.att.gifCount())
	}
	p.again(t, cid, func() {})
	if p.holds() != "" || p.c.att.gifCount() != 0 {
		t.Errorf("it went, and the field has %q and %d GIFs", p.holds(), p.c.att.gifCount())
	}
}

// What was written since in another field of the conversation is in both, and stays when the
// first message arrives, and when either is closed.
func TestPutBackAndMoreInAnother(t *testing.T) {
	p := newPaneSend(t)
	cid := p.refused(t, "look at this")
	first := p.c
	second := New(p.e.h, tChGen, "")
	p.c = second
	p.turns(5)
	n := second.ed.Doc().Len()
	second.ed.SetSelection(n, n)
	second.ed.InsertText(" and more")
	p.turns(200)
	id := second.serverDraftID()
	deleted := len(p.e.slack.called("drafts.delete"))
	kept := func(when string) {
		t.Helper()
		for name, c := range map[string]*Composer{"first": first, "second": second} {
			if got := strings.TrimSpace(c.DocText()); !c.closed && got != "look at this and more" {
				t.Errorf("%s: the %s has %q", when, name, got)
			}
		}
		if d := loadDraft(tChGen, ""); d == nil || strings.TrimSpace(d.Text()) != "look at this and more" {
			t.Errorf("%s: the draft is %v", when, d)
		}
		if now := second.serverDraftID(); id == "" || now != id || len(p.e.slack.called("drafts.delete")) != deleted {
			t.Errorf("%s: the one that is saved was %q and is %q", when, id, now)
		}
	}
	p.again(t, cid, func() {})
	p.turns(50)
	kept("after it went")
	second.Close()
	p.c = first
	p.turns(50)
	kept("with the second closed")
	first.Close()
	kept("with both closed")
}

// Every field is closed when it arrives: its draft goes all the same.
func TestPutBackClosedWhenItArrives(t *testing.T) {
	p := newPaneSend(t)
	p.again(t, p.refused(t, "look at this"), func() { p.c.Close() })
	p.c = New(p.e.h, tChGen, "")
	t.Cleanup(p.c.Close)
	p.turns(50)
	p.c.Close()
	p.c = New(p.e.h, tChGen, "")
	t.Cleanup(p.c.Close)
	if p.turns(5); p.holds() != "" {
		t.Errorf("it went, and the conversation has the draft %q", p.holds())
	}
}

// It was sent from the field too, which was held by a question, and arrived from the list
// before the answer was no.
func TestPutBackWhileAsked(t *testing.T) {
	p := newPaneSend(t)
	cid := p.refused(t, "look at this")
	o := &outgoing{doc: p.c.ed.Doc().Clone(), was: p.c.one.back, wasHad: p.c.one.had}
	p.c.one.back = nil
	p.c.clearForSend()()
	p.again(t, cid, func() {})
	p.c.restoreSend(o)
	if p.turns(5); p.holds() != "" {
		t.Errorf("it went, and the field has %q", p.holds())
	}
}
