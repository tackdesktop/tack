package composer

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/slack"
)

func saysOne(s string) richtext.Doc {
	return richtext.Doc{Blocks: []richtext.Block{{Kind: richtext.Paragraph, Spans: []richtext.Span{{Kind: richtext.Text, Text: s}}}}}
}

// another saves a draft of e's conversation that came from somewhere else.
func (e *refusals) another(t *testing.T, text string) core.Draft {
	t.Helper()
	d, err := e.app.SaveDraft(context.Background(), core.DraftOpts{Channel: e.ch, Text: text,
		Blocks: json.RawMessage(`[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"` + text + `"}]}]}]`)})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// The message that was to be answered is let go of when a draft that answers nobody comes to the
// field, unless it was chosen since the field opened.
func TestStaleAnswer(t *testing.T) {
	soonDrafts(t)
	e := newRefusals(t)
	ana := core.Message{TS: "1700000000.000100", Username: "Ana", Text: "quando sobe?"}
	c := New(e.h, e.ch, "")
	e.frame(c)
	c.Quote(ana)
	e.turn(c, 100*time.Millisecond)
	c.Close()
	c = New(e.h, e.ch, "")
	if e.turn(c, 50*time.Millisecond); c.att.answer() == nil {
		t.Error("with nothing written, what it answers is gone as it opens again")
	}
	c.Close()
	d := e.another(t, "outro")
	c = New(e.h, e.ch, "")
	t.Cleanup(c.Close)
	e.until(t, "the draft never came", c, func() bool { return c.DocText() == "outro" })
	if c.att.answer() != nil {
		t.Error("a draft that answers nobody is an answer")
	}

	w := New(e.h, e.ch, "")
	t.Cleanup(w.Close)
	w.ed.SetDoc(NewDoc())
	w.att.setAnswer(nil)
	w.Quote(ana)
	if w.applyServerDraft(d); w.att.answer() == nil {
		t.Error("what was chosen as the draft came is gone")
	}
}

// A field with only a GIF that wasn't saved is saved before another draft takes its place.
func TestOnlyAGifBeforeAnother(t *testing.T) {
	soonDrafts(t)
	e := newRefusals(t)
	var no atomic.Bool
	no.Store(true)
	e.fs.SetHook(func(m string, _ url.Values) (any, bool) {
		if strings.HasPrefix(m, "drafts.create") && no.Load() {
			return map[string]any{"ok": false, "error": "internal_error"}, true
		}
		return nil, false
	})
	t.Cleanup(func() { e.fs.SetHook(nil) })
	c := New(e.h, e.ch, "")
	e.frame(c)
	c.att.addGif(testGif("a").Selected(true))
	e.until(t, "it was never refused", c, func() bool { return c.dsync.synced == unsyncedVer })
	c.Close()
	elsewhere := New(e.h, "C0OTHER", "")
	t.Cleanup(elsewhere.Close)
	e.turn(elsewhere, 100*time.Millisecond)
	no.Store(false)
	SelectStashedDraft(e.h, nil, e.ch, "", e.another(t, "outro"))
	e.until(t, "the GIF is gone", elsewhere, func() bool {
		ds, gifs := e.fs.LiveDrafts(), 0
		for _, d := range ds {
			if slack.Holds(d.Attachments) {
				gifs++
			}
		}
		return len(ds) == 2 && gifs == 1
	})
}

// A file added to a change that is refused while the next change is being written goes to that
// one: it is the only place where it is seen.
func TestRefusedWhileTheNextIsWritten(t *testing.T) {
	e := newRefusals(t)
	gates := []chan struct{}{make(chan struct{}), make(chan struct{})}
	var mu sync.Mutex
	began, ended := 0, 0
	e.fs.SetHook(func(method string, _ url.Values) (any, bool) {
		if method != "chat.update" {
			return nil, false
		}
		mu.Lock()
		i := began
		began++
		mu.Unlock()
		<-gates[i]
		defer func() { mu.Lock(); ended++; mu.Unlock() }()
		return map[string]any{"ok": false, "error": "cant_update_message"}, true
	})
	t.Cleanup(func() { e.fs.SetHook(nil) })
	is := func(n *int, k int) func() bool {
		return func() bool { mu.Lock(); defer mu.Unlock(); return *n >= k }
	}
	m := core.Message{Channel: e.ch, TS: "1762700000.000300", User: e.app.Self().ID, Text: "original", Doc: saysOne("original")}
	other := New(e.h, e.ch, "")
	t.Cleanup(other.Close)
	t.Cleanup(func() { forgetEdits(e.app) })
	a := NewEdit(e.h, m, func() {})
	e.frame(a)
	a.att.add("contrato.txt", []byte("x"))
	e.until(t, "the file never went", a, func() bool { return len(a.att.draftFileIDs()) == 1 })
	a.ed.InsertText("primeira ")
	a.submit()
	e.until(t, "it was never saved", other, is(&began, 1))
	b := NewEdit(e.h, m, func() {})
	e.frame(b)
	b.ed.InsertText("segunda ")
	close(gates[0])
	e.until(t, "the first never ended", other, is(&ended, 1))
	e.until(t, "the change being written doesn't have the file", other, func() bool { return b.att.Len() == 1 })
	if !strings.Contains(wrote(b), "segunda") {
		t.Errorf("it says %q", wrote(b))
	}
	b.submit()
	e.until(t, "the second was never saved", other, is(&began, 2))
	close(gates[1])
	e.until(t, "it never opened again", other, AnyEditLeft)
	c := NewEdit(e.h, m, func() {})
	e.frame(c)
	if c.att.Len() != 1 || !strings.Contains(wrote(c), "segunda") {
		t.Errorf("it opens with %d files and %q", c.att.Len(), wrote(c))
	}
	c.finishEdit()
}

// What is changed is the message as it was written, whatever language it is read in; and a change
// takes no GIFs, which it couldn't send.
func TestEditOfATranslation(t *testing.T) {
	e := newRefusals(t)
	m := core.Message{Channel: e.ch, TS: "1762700000.000300", User: e.app.Self().ID, Text: "original", Doc: saysOne("traduzido"),
		Translation: &core.Translation{State: core.TranslationDone, To: "pt", Shown: true, Original: saysOne("original")}}
	c := NewEdit(e.h, m, func() {})
	t.Cleanup(func() { forgetEdits(e.app) })
	if e.frame(c); wrote(c) != "original" {
		t.Errorf("the change starts from %q", wrote(c))
	}
	field := New(e.h, e.ch, "")
	t.Cleanup(field.Close)
	e.app.SetTeamPrefs(map[string]json.RawMessage{"allow_native_gif_picker": json.RawMessage("true")})
	if !field.takesGifs() || c.takesGifs() {
		t.Errorf("a field takes GIFs: %v; a change: %v", field.takesGifs(), c.takesGifs())
	}
	c.finishEdit()
}

// unsends is a host whose last message is said.
type unsends struct {
	Host
	said string
}

func (h unsends) UnsendLast(_, _ string, put func(*Doc)) {
	d := NewDoc()
	d.Insert(0, h.said, Attr{})
	put(d)
}

// What is unsent is in the field as it was: the message it answers over it, and its GIF.
func TestUnsendAnAnswer(t *testing.T) {
	for _, quoted := range []bool{false, true} {
		t.Run(fmt.Sprintf("an answer %v", quoted), func(t *testing.T) {
			e := newRefusals(t)
			c := New(unsends{e.h, "Ana quando sobe? amanhã"}, e.ch, "")
			t.Cleanup(c.Close)
			e.frame(c)
			want := "Ana quando sobe? amanhã"
			if quoted {
				c.Quote(core.Message{TS: "1700000000.000100", Username: "Ana", Text: "quando sobe?"})
				want = "amanhã"
			}
			c.att.addGif(testGif("a").Selected(true))
			c.ed.InsertText("amanhã")
			c.submit()
			e.until(t, "it was never sent", c, func() bool { return !c.unsendBy.IsZero() && c.ed.Empty() })
			if c.att.answer() != nil || c.att.gifCount() != 0 {
				t.Error("sent, something of it stays")
			}
			if !c.tryUnsend() {
				t.Fatal("it can't be unsent")
			}
			e.until(t, "it never came back", c, func() bool { return !c.ed.Empty() })
			if c.DocText() != want || (c.att.answer() != nil) != quoted || c.att.gifCount() != 1 {
				t.Errorf("it has %q, %d GIFs, and answers: %v", c.DocText(), c.att.gifCount(), c.att.answer() != nil)
			}
		})
	}
}
