package composer

import (
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/store"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// two are two open fields of one conversation.
func two(t *testing.T) (p *paneSend, a, b *Composer) {
	p = newPaneSend(t)
	a = p.c
	b = New(p.e.h, tChGen, "")
	t.Cleanup(b.Close)
	return p, a, b
}

func wrote(c *Composer) string { return strings.TrimSpace(c.DocText()) }

// Two fields of a conversation are one draft: both have what is written in either, it is
// saved once, and sent from one it leaves the other.
func TestTwoFieldsOneDraft(t *testing.T) {
	p, a, b := two(t)
	a.ed.InsertText("one")
	p.turns(3)
	p.c = b
	b.ed.InsertText(" two")
	p.turns(200)
	if wrote(a) != "one two" || wrote(b) != "one two" {
		t.Fatalf("they have %q and %q", wrote(a), wrote(b))
	}
	saves := func() int { return len(p.e.slack.called("drafts.create")) + len(p.e.slack.called("drafts.update")) }
	n := saves()
	b.ed.InsertText("!")
	p.turns(200)
	if got := saves() - n; got != 1 || wrote(a) != "one two!" {
		t.Errorf("one change was saved %d times, and the other has %q", got, wrote(a))
	}
	b.ed.SetSelection(1, 1) // the caret of who is writing stays where it is
	p.c = a
	a.ed.InsertText("?")
	p.turns(3)
	if s, e := b.ed.Selection(); s != 1 || e != 1 || wrote(b) != "one two!?" {
		t.Errorf("a letter in the other moved the caret to %d, %d: %q", s, e, wrote(b))
	}
	p.turns(200)
	n = saves()
	p.c = a
	a.Close()
	p.turns(100)
	if got := saves() - n; got != 0 {
		t.Errorf("closing one saved %d times what was saved", got)
	}
	if s, e := b.ed.Selection(); s != 1 || e != 1 {
		t.Errorf("closing the other moved the caret to %d, %d", s, e)
	}
	p.c = b
	b.submit()
	p.turns(200)
	if d := loadDraft(tChGen, ""); wrote(b) != "" || d != nil || b.serverDraftID() != "" {
		t.Errorf("sent, there is %q, %v and %q", wrote(b), d, b.serverDraftID())
	}
}

// One is sent, and the other is emptied with it; what is being answered is of both.
func TestTwoFieldsSend(t *testing.T) {
	p, a, b := two(t)
	a.Quote(core.Message{TS: "1700000000.000100", Username: "Ana", Text: "what"})
	a.ed.InsertText("that")
	p.turns(3)
	if b.att.answer() == nil {
		t.Fatal("the other answers nobody")
	}
	p.c = b
	b.submit()
	p.turns(100)
	if wrote(a) != "" || wrote(b) != "" || a.att.answer() != nil {
		t.Errorf("sent from the other, they have %q and %q, answering %v", wrote(a), wrote(b), a.att.answer())
	}
	sent := p.e.slack.called("chat.postMessage")
	if len(sent) != 1 {
		t.Fatalf("%d were sent", len(sent))
	}
	if ts, _ := slack.CutQuote([]byte(sent[0].Get("blocks"))); ts != "1700000000.000100" {
		t.Errorf("it answers %q", ts)
	}
}

// A file of the draft is in both, and its change is saved with what both have, whichever
// field is open.
func TestTwoFieldsFile(t *testing.T) {
	p, a, b := two(t)
	a.ed.InsertText("with a file")
	p.turns(3)
	b.Close()
	a.ed.InsertText(" now")
	p.turns(200)
	has := func(when, want string) {
		t.Helper()
		d := loadDraft(tChGen, "")
		if d == nil || strings.TrimSpace(d.Text()) != want {
			t.Errorf("%s: the draft is %v, want %q", when, d, want)
		}
		all := append(p.e.slack.called("drafts.create"), p.e.slack.called("drafts.update")...)
		if last := all[len(all)-1].Get("blocks"); !strings.Contains(last, want) {
			t.Errorf("%s: saved as %s", when, last)
		}
	}
	a.AttachFile("notes.txt", []byte("the notes")) // the field opened last, now closed, hears of it
	p.turns(300)
	has("one open", "with a file now")
	a.ed.InsertText(" again")
	p.turns(3)
	a.Close()
	p.c = New(p.e.h, tChOpen, "")
	t.Cleanup(p.c.Close)
	b.attChanged() // what was being sent up arrives with the conversation closed
	p.turns(300)
	has("none open", "with a file now again")
}

// Nothing that failed goes over what was written in the other meanwhile.
func TestTwoFieldsFailed(t *testing.T) {
	p, a, b := two(t)
	a.Close()
	p.c = b
	b.ed.InsertText("the next one")
	p.turns(3)
	d := NewDoc()
	d.Insert(0, "the one before", Attr{})
	a.restoreSend(&outgoing{doc: d})
	p.turns(5)
	if wrote(b) != "the next one" {
		t.Errorf("there is %q", wrote(b))
	}
	b.ed.SetDoc(NewDoc())
	b.changed()
	a.restoreSend(&outgoing{doc: d})
	p.e.until(5*time.Second, "it back in the one open", p.frame, func() bool { return wrote(b) == "the one before" })
}

// A draft picked from the list with the conversation open twice is in both, and what the
// other had is kept.
func TestTwoFieldsPicked(t *testing.T) {
	p, a, b := two(t)
	a.ed.InsertText("mine")
	p.turns(200)
	SelectStashedDraft(p.e.h, b, tChGen, "", core.Draft{ID: "Dr9", Text: "the picked one"})
	p.e.until(5*time.Second, "it in both", p.frame, func() bool { return wrote(a) == "the picked one" && wrote(b) == "the picked one" })
	p.c = b
	b.ed.InsertText(" and more")
	p.turns(200)
	all := p.e.slack.called("drafts.update")
	if len(all) == 0 || all[len(all)-1].Get("draft_id") != "Dr9" || !strings.Contains(all[len(all)-1].Get("blocks"), "the picked one and more") {
		t.Errorf("saved as %v", all)
	}
}

// "Save as draft" in one just after a letter in the other empties both.
func TestTwoFieldsStashed(t *testing.T) {
	p, a, b := two(t)
	p.c = b
	b.ed.InsertText("for later")
	p.turns(2)
	p.c = a
	a.saveAsDraft()
	p.turns(200)
	if wrote(a) != "" || wrote(b) != "" {
		t.Errorf("they have %q and %q", wrote(a), wrote(b))
	}
}

// An edit of a message of the conversation isn't its draft.
func TestTwoFieldsAndEdit(t *testing.T) {
	p, a, b := two(t)
	a.ed.InsertText("the draft")
	p.turns(3)
	e := NewEdit(p.e.h, core.Message{Channel: tChGen, TS: "1700000000.000100", Text: "sent before"}, func() {})
	e.ed.InsertText(" edited")
	e.changed()
	b.ed.InsertText(" goes on")
	b.changed()
	if wrote(a) != "the draft goes on" || wrote(e) != "sent before edited" {
		t.Errorf("they have %q and %q", wrote(a), wrote(e))
	}
	e.Close()
}

// "Also send to #channel" is of both, and of one opened after.
func TestTwoFieldsBroadcast(t *testing.T) {
	p := newPaneSend(t)
	const thread = "1700000000.000100"
	open := func() *Composer {
		c := New(p.e.h, tChGen, thread)
		t.Cleanup(c.Close)
		return c
	}
	t.Cleanup(func() { clearDraft(tChGen, thread) })
	a, b := open(), open()
	a.setBroadcast(true)
	c := open()
	c.ed.InsertText("x")
	c.changed()
	if !a.broadcast || !b.broadcast || !c.broadcast {
		t.Errorf("ticked in one, they have %v, %v and %v", a.broadcast, b.broadcast, c.broadcast)
	}
	b.setBroadcast(false)
	if a.broadcast || c.broadcast {
		t.Error("the tick stays")
	}
}

// One that was closed since is refused its save: the one open saves it.
func TestTwoFieldsRefusedSave(t *testing.T) {
	p, a, b := two(t)
	a.ed.InsertText("one")
	a.changed()
	v, av := a.dsync.synced, a.dsync.syncedAtt
	a.Close()
	p.c = b
	a.saved(v, av, errDraftUploading)
	if b.dsync.synced == b.ed.Version() || b.dsync.retry == nil {
		t.Error("nobody saves it again")
	}
}

// A link of Slack's pasted in one field is resolved after it was closed, or while the other
// is written in: what is there stays, and so does its caret.
func TestTwoFieldsPastedLink(t *testing.T) {
	for _, closed := range []bool{true, false} {
		app, fs := syntheticApp(t, func(*store.Store) {})
		stubTyping(t)
		fs.mu.Lock()
		fs.reply = map[string]any{"chat.slugifyUrl": lsSlugReply([2]string{lsShort, lsShortLabel})}
		fs.mu.Unlock()
		h := &ovHost{slickHost: &slickHost{app: app, th: theme.New(false)}}
		a := freshComposer(t, h)
		b := New(h, a.ch, a.ts)
		t.Cleanup(func() { b.Close(); clearDraft(a.ch, a.ts) })
		a.PasteText(lsShort + " ")
		a.changed()
		b.ed.InsertText("and what came after")
		b.changed()
		if closed {
			a.Close()
		}
		b.ed.SetSelection(0, 0)
		b.ed.InsertText("see ")
		b.changed()
		for end := time.Now().Add(5 * time.Second); b.ed.Doc().Text() == "see "+lsShort+" and what came after" && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			runRestores()
		}
		want := "see " + lsShortLabel + " and what came after"
		d := loadDraft(a.ch, a.ts)
		if got := wrote(b); !strings.Contains(got, "and what came after") || strings.Contains(got, lsShort) || d == nil || strings.TrimSpace(d.Text()) != got {
			t.Errorf("closed %v: it has %q, want %q, and the draft is %v", closed, got, want, d)
		}
		if s, e := b.ed.Selection(); s != 4 || e != 4 {
			t.Errorf("closed %v: the caret went to %d, %d", closed, s, e)
		}
		if !closed && wrote(a) != wrote(b) {
			t.Errorf("they have %q and %q", wrote(a), wrote(b))
		}
		if b.ed.Undo(); !strings.Contains(wrote(b), lsShort) {
			t.Errorf("closed %v: undone, it has %q", closed, wrote(b))
		}
	}
}

// The link that was pasted is of nothing: what was written in the other field meanwhile is
// saved all the same.
func TestTwoFieldsPastedNothing(t *testing.T) {
	old := draftSyncDelay
	draftSyncDelay = 300 * time.Millisecond
	t.Cleanup(func() { draftSyncDelay = old })
	for name, reply := range map[string]map[string]any{
		"a link of something": lsSlugReply([2]string{lsShort, lsShortLabel}),
		"a link of nothing":   {"ok": true, "slugs": map[string]any{}},
		"a failure":           {"ok": false, "error": "internal_error"},
	} {
		app, fs := syntheticApp(t, func(*store.Store) {})
		stubTyping(t)
		fs.mu.Lock()
		fs.reply = map[string]any{"chat.slugifyUrl": reply}
		fs.mu.Unlock()
		h := &ovHost{slickHost: &slickHost{app: app, th: theme.New(false)}}
		a := freshComposer(t, h)
		b := New(h, a.ch, a.ts)
		t.Cleanup(func() { b.Close(); clearDraft(a.ch, a.ts) })
		a.PasteText(lsShort + " ")
		a.changed()
		b.ed.InsertText("typed in the other")
		b.changed()
		saved := func() bool {
			for _, f := range append(fs.called("drafts.create"), fs.called("drafts.update")...) {
				if strings.Contains(f.Get("blocks"), "typed in the other") {
					return true
				}
			}
			return false
		}
		for end := time.Now().Add(5 * time.Second); !saved() && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			runRestores()
		}
		if !saved() {
			t.Errorf("%s: it isn't saved", name)
		}
	}
}
