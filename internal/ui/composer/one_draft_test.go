package composer

import (
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/slack"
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
	if saves := len(p.e.slack.called("drafts.create")) + len(p.e.slack.called("drafts.update")); saves == 0 || saves > 2 {
		t.Errorf("it was saved %d times", saves)
	}
	b.ed.SetSelection(1, 1) // the caret of who is writing stays where it is
	p.c = a
	a.Close()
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
	if b.one.quote == nil {
		t.Fatal("the other answers nobody")
	}
	p.c = b
	b.submit()
	p.turns(100)
	if wrote(a) != "" || wrote(b) != "" || a.one.quote != nil {
		t.Errorf("sent from the other, they have %q and %q, answering %v", wrote(a), wrote(b), a.one.quote)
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
