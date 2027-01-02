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
	"github.com/some-du6e/clack/internal/slack"
)

// fieldWith is an open field of e's conversation with text, which Slack has in draft id.
func (e *refusals) fieldWith(t *testing.T, text string) (c *Composer, id string) {
	t.Helper()
	c = New(e.h, e.ch, "")
	t.Cleanup(func() { c.Close() })
	e.frame(c)
	c.ed.InsertText(text)
	e.saved(t, c)
	return c, attachedDraftID(c.key())
}

// saved waits for Slack to have what c has.
func (e *refusals) saved(t *testing.T, c *Composer) {
	t.Helper()
	e.until(t, "the draft was never saved", c, func() bool {
		n, dirty := draftKeyBusy(c.key())
		return attachedDraftID(c.key()) != "" && n == 0 && !dirty && c.dsync.synced == c.ed.Version() && c.dsync.syncedAtt == c.attVer
	})
}

// turn draws c for a while.
func (e *refusals) turn(c *Composer, d time.Duration) {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		e.frame(c)
	}
}

func soonDrafts(t *testing.T) {
	d := draftSyncDelay
	draftSyncDelay = 30 * time.Millisecond
	t.Cleanup(func() { draftSyncDelay = d })
}

// A draft that is scheduled, sent or deleted in Drafts & sent, or on another device, isn't in
// its conversation's field any more, open or closed, and what is written there next is another
// one: it was taken for a change of the scheduled message, which didn't go then.
func TestFieldLetsGo(t *testing.T) {
	soonDrafts(t)
	for _, how := range []string{"scheduled", "sent", "deleted"} {
		for _, where := range []string{"by the page", "elsewhere", "with the field closed", "by the page with the field closed"} {
			t.Run(how+" "+where, func(t *testing.T) {
				e := newRefusals(t)
				c, id := e.fieldWith(t, "segue o contrato")
				if strings.Contains(where, "closed") {
					c.Close()
				}
				back := func() {}
				if strings.HasPrefix(where, "by the page") {
					back = LetGo(e.h, id)
					if got := HasDraft(e.ch, ""); got {
						t.Error("the conversation keeps what was let go of")
					}
				}
				var err error
				switch ctx := context.Background(); how {
				case "scheduled":
					_, err = e.app.RescheduleMessage(ctx, id, time.Now().Add(time.Hour).Unix())
				case "sent":
					_, err = e.app.SendDraft(ctx, id)
				default:
					err = e.app.DeleteDraft(ctx, id)
				}
				back()
				if err != nil {
					t.Fatal(err)
				}
				if c.closed {
					c = New(e.h, e.ch, "")
					defer c.Close()
				}
				e.turn(c, 200*time.Millisecond)
				if got := c.DocText(); got != "" {
					t.Fatalf("the field still has %q", got)
				}
				c.ed.InsertText("outra coisa")
				e.saved(t, c)
				if attachedDraftID(c.key()) == id {
					t.Error("what was written next is saved in the one that left")
				}
				for _, d := range e.fs.LiveDrafts() {
					if d.ID == id && (how != "scheduled" || d.DateScheduled == 0 || !strings.Contains(string(d.Blocks), "segue o contrato")) {
						t.Errorf("the one that left is %+v", d)
					}
				}
			})
		}
	}
}

// One that is refused is in the field again, and one that was changed in the page is there as
// it is now.
func TestFieldTakesItBack(t *testing.T) {
	soonDrafts(t)
	e := newRefusals(t)
	c, id := e.fieldWith(t, "segue o contrato")
	back := LetGo(e.h, id)
	e.turn(c, 100*time.Millisecond)
	if got := c.DocText(); got != "" {
		t.Fatalf("while it is being sent the field has %q", got)
	}
	back()
	e.until(t, "the field never took it back", c, func() bool { return c.DocText() == "segue o contrato" })
	e.saved(t, c)
	back = LetGo(e.h, id)
	if _, err := e.app.SaveDraft(context.Background(), core.DraftOpts{ID: id, Channel: e.ch, Text: "segue a minuta"}); err != nil {
		t.Fatal(err)
	}
	back()
	e.until(t, "the field never had what the page saved", c, func() bool { return c.DocText() == "segue a minuta" })
	c.ed.InsertText("!")
	e.saved(t, c)
	if got := attachedDraftID(c.key()); got != id {
		t.Errorf("it is saved in %q, not in %q", got, id)
	}
	if n := len(e.fs.LiveDrafts()); n != 1 {
		t.Errorf("%d drafts", n)
	}
}

// What wasn't saved yet when the draft left stays in the field, and is saved as another one,
// also when its save was on its way.
func TestFieldKeepsWhatIsNew(t *testing.T) {
	soonDrafts(t)
	for _, when := range []string{"just written", "being saved"} {
		t.Run(when, func(t *testing.T) {
			e := newRefusals(t)
			c, id := e.fieldWith(t, "segue")
			var hold sync.Mutex
			if when == "being saved" {
				hold.Lock()
				asked := make(chan bool, 9)
				e.fs.SetHook(func(method string, f url.Values) (any, bool) {
					if method == "drafts.update" && f.Get("date_scheduled") == "" {
						asked <- true
						hold.Lock()
						hold.Unlock()
					}
					return nil, false
				})
				t.Cleanup(func() { e.fs.SetHook(nil) })
				c.ed.InsertText(" o contrato")
				e.until(t, "it was never saved", c, func() bool { return len(asked) > 0 })
			} else {
				draftSyncDelay = time.Hour
				c.ed.InsertText(" o contrato")
				e.frame(c)
				draftSyncDelay = 30 * time.Millisecond
			}
			if _, err := e.app.RescheduleMessage(context.Background(), id, time.Now().Add(time.Hour).Unix()); err != nil {
				t.Fatal(err)
			}
			e.turn(c, 100*time.Millisecond)
			if when == "being saved" {
				hold.Unlock()
			} else {
				c.syncDraftSoon()
			}
			e.saved(t, c)
			if got := c.DocText(); got != "segue o contrato" {
				t.Errorf("the field has %q", got)
			}
			if got := attachedDraftID(c.key()); got == id {
				t.Error("it is saved in the scheduled one")
			}
			var all []string
			for _, d := range e.fs.LiveDrafts() {
				all = append(all, d.ID)
				if d.ID == id && d.DateScheduled == 0 {
					t.Error("it isn't scheduled any more")
				}
			}
			if len(all) != 2 {
				t.Errorf("there are the drafts %q", all)
			}
		})
	}
}

// A field whose draft is no more saves in another one: it asked for the same again, for good.
func TestFieldOfADeadDraft(t *testing.T) {
	soonDrafts(t)
	e := newRefusals(t)
	c, id := e.fieldWith(t, "segue")
	e.fs.SetHook(func(method string, f url.Values) (any, bool) {
		if f.Get("draft_id") == id {
			return map[string]any{"ok": false, "error": "draft_not_found"}, true
		}
		return nil, false
	})
	t.Cleanup(func() { e.fs.SetHook(nil) })
	c.ed.InsertText(" o contrato")
	e.until(t, "it was never saved", c, func() bool { return attachedDraftID(c.key()) != id && attachedDraftID(c.key()) != "" })
	if got := c.DocText(); got != "segue o contrato" {
		t.Errorf("the field has %q", got)
	}
}

// A message that was scheduled as an answer isn't anymore, and is in the field: what it
// answers is over the box, and not among its words.
func TestFieldTakesAnAnswer(t *testing.T) {
	soonDrafts(t)
	e := newRefusals(t)
	blocks := slack.WithQuote(slack.QuoteBlock("1700000000.000100", "Ana", "quando sobe?\nhoje?"),
		json.RawMessage(`[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"amanhã"}]}]}]`))
	d, err := e.app.SaveDraft(context.Background(), core.DraftOpts{Channel: e.ch, Blocks: blocks})
	if err != nil {
		t.Fatal(err)
	}
	c := New(e.h, e.ch, "")
	defer c.Close()
	e.until(t, "the field never took it", c, func() bool { return c.DocText() != "" })
	if got := c.DocText(); got != "amanhã" {
		t.Errorf("the field has %q", got)
	}
	if q := c.att.answer(); q == nil || *q != (quoting{ts: "1700000000.000100", who: "Ana", text: "quando sobe?\nhoje?"}) {
		t.Errorf("it answers %+v", q)
	}
	if got := attachedDraftID(c.key()); got != d.ID {
		t.Errorf("it is attached to %q, not to %q", got, d.ID)
	}
	sent := make(chan json.RawMessage, 1)
	e.fs.SetHook(func(method string, f url.Values) (any, bool) {
		if method == "chat.postMessage" {
			sent <- json.RawMessage(f.Get("blocks"))
		}
		return nil, false
	})
	defer e.fs.SetHook(nil)
	c.submit()
	var went json.RawMessage
	e.until(t, "it never went", c, func() bool {
		select {
		case went = <-sent:
			return true
		default:
			return false
		}
	})
	if of, rest := slack.CutQuote(went); of != "1700000000.000100" || slack.Said("", rest) != "amanhã" {
		t.Errorf("what goes is %s", went)
	}
}

// A list of the drafts that was asked before one was sent, or deleted, and is answered after:
// that one isn't in the field again, nor in a list.
func TestFieldAndALateList(t *testing.T) {
	soonDrafts(t)
	e := newRefusals(t)
	c, id := e.fieldWith(t, "segue o contrato")
	asked, answer := make(chan bool), make(chan bool)
	e.fs.SetHook(func(method string, f url.Values) (any, bool) {
		if method != "drafts.list" {
			return nil, false
		}
		was := e.fs.Handle(method, f)
		asked <- true
		<-answer
		return was, true
	})
	listed := make(chan []core.Draft)
	go func() {
		ds, _ := e.app.Drafts(context.Background())
		listed <- ds
	}()
	<-asked
	e.fs.SetHook(nil)
	back := LetGo(e.h, id)
	if err := e.app.DeleteDraft(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	back()
	close(answer)
	if ds := <-listed; len(ds) != 0 {
		t.Errorf("the list has %d", len(ds))
	}
	e.turn(c, 200*time.Millisecond)
	if got := c.DocText(); got != "" || attachedDraftID(c.key()) != "" {
		t.Errorf("the field has %q, of %q", got, attachedDraftID(c.key()))
	}
}

// One is deleted on another device, and the window draws as the field hears of it.
func TestFieldDrawnAsItLetsGo(t *testing.T) {
	soonDrafts(t)
	e := newRefusals(t)
	c, id := e.fieldWith(t, "segue o contrato")
	was := core.DraftLeft
	defer func() { core.DraftLeft = was }()
	core.DraftLeft = func(a *core.App, id string) {
		was(a, id)
		e.frame(c)
	}
	if err := e.app.DeleteDraft(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	e.turn(c, 200*time.Millisecond)
	if got := c.DocText(); got != "" {
		t.Errorf("the field has %q", got)
	}
}

// The conversation is open twice, the second time before what was written in the first is
// saved: both let go of it.
func TestTwoFieldsLetGo(t *testing.T) {
	soonDrafts(t)
	draftSyncDelay = 300 * time.Millisecond
	e := newRefusals(t)
	a := New(e.h, e.ch, "")
	defer a.Close()
	e.frame(a)
	a.ed.InsertText("segue o contrato")
	e.turn(a, 50*time.Millisecond)
	b := New(e.h, e.ch, "")
	defer b.Close()
	e.frame(b)
	e.saved(t, a)
	id := attachedDraftID(a.key())
	back := LetGo(e.h, id)
	if _, err := e.app.RescheduleMessage(context.Background(), id, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	back()
	e.turn(a, 100*time.Millisecond)
	e.turn(b, 100*time.Millisecond)
	if a.DocText() != "" || b.DocText() != "" {
		t.Errorf("they have %q and %q", a.DocText(), b.DocText())
	}
	b.ed.InsertText("outra")
	e.turn(b, 50*time.Millisecond)
	e.saved(t, b)
	if n := len(e.fs.LiveDrafts()); n != 2 {
		t.Errorf("there are %d drafts", n)
	}
}

// An answer that the page couldn't schedule is an answer still.
func TestFieldTakesItsAnswerBack(t *testing.T) {
	soonDrafts(t)
	e := newRefusals(t)
	c, id := e.fieldWith(t, "amanhã")
	c.Quote(core.Message{TS: "1700000000.000100", Username: "Ana", Text: "quando sobe?"})
	e.turn(c, 100*time.Millisecond)
	e.saved(t, c)
	back := LetGo(e.h, id)
	e.turn(c, 50*time.Millisecond)
	if c.DocText() != "" || c.att.answer() != nil {
		t.Fatalf("it has %q, answering %v", c.DocText(), c.att.answer())
	}
	back()
	e.until(t, "the field never took it back", c, func() bool { return c.DocText() == "amanhã" })
	if q := c.att.answer(); q == nil || q.ts != "1700000000.000100" {
		t.Errorf("it answers %+v", q)
	}
}

// What a draft answers is in it, whatever happens to the field.
func TestDraftKeepsItsAnswer(t *testing.T) {
	const ana = "1700000000.000100"
	setUp := func(t *testing.T) (*refusals, *Composer) {
		soonDrafts(t)
		e := newRefusals(t)
		c, _ := e.fieldWith(t, "amanhã")
		c.Quote(core.Message{TS: ana, Username: "Ana", Text: "quando sobe?"})
		e.turn(c, 100*time.Millisecond)
		e.saved(t, c)
		return e, c
	}
	answers := func(c *Composer) string {
		if q := c.att.answer(); q != nil {
			return q.ts
		}
		return ""
	}
	// draft is what Slack has of it: the message it answers and its words
	draft := func(t *testing.T, e *refusals, id string) (ts, text string) {
		t.Helper()
		ds, err := e.app.Drafts(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range ds {
			if d.ID == id {
				ts, _, _ = slack.Quoted(d.Blocks)
				return ts, DraftPreview(d)
			}
		}
		t.Fatalf("there is no draft %q among %d", id, len(ds))
		return "", ""
	}
	t.Run("saved", func(t *testing.T) {
		e, c := setUp(t)
		id := attachedDraftID(c.key())
		if ts, text := draft(t, e, id); ts != ana || text != "amanhã" {
			t.Errorf("the draft answers %q and says %q", ts, text)
		}
		c.ed.InsertText(" cedo")
		e.turn(c, 100*time.Millisecond)
		e.saved(t, c)
		if ts, text := draft(t, e, id); ts != ana || text != "amanhã cedo" {
			t.Errorf("changed, it answers %q and says %q", ts, text)
		}
		c.att.setAnswer(nil) // the x
		e.turn(c, 100*time.Millisecond)
		e.saved(t, c)
		if ts, text := draft(t, e, id); ts != "" || text != "amanhã cedo" {
			t.Errorf("without the quote, it answers %q and says %q", ts, text)
		}
	})
	t.Run("closed and opened", func(t *testing.T) {
		e, c := setUp(t)
		c.Close()
		c = New(e.h, e.ch, "")
		defer c.Close()
		e.turn(c, 50*time.Millisecond)
		if c.DocText() != "amanhã" || answers(c) != ana {
			t.Errorf("it has %q, answering %q", c.DocText(), answers(c))
		}
	})
	t.Run("another one picked, and back", func(t *testing.T) {
		e, c := setUp(t)
		id := attachedDraftID(c.key())
		other, err := e.app.SaveDraft(context.Background(), core.DraftOpts{Channel: e.ch, Text: "outro",
			Blocks: json.RawMessage(`[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"outro"}]}]}]`)})
		if err != nil {
			t.Fatal(err)
		}
		SelectStashedDraft(e.h, c, e.ch, "", other)
		e.until(t, "it was never picked", c, func() bool { return c.DocText() == "outro" })
		if answers(c) != "" {
			t.Errorf("the other answers %q", answers(c))
		}
		e.turn(c, 50*time.Millisecond)
		c.Close()
		e.saved(t, c)
		ds, err := e.app.Drafts(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range ds {
			if d.ID == id {
				SelectStashedDraft(e.h, nil, e.ch, "", d) // from the sidebar, with no field open
			}
		}
		c = New(e.h, e.ch, "")
		defer c.Close()
		e.turn(c, 50*time.Millisecond)
		if c.DocText() != "amanhã" || answers(c) != ana {
			t.Errorf("back, it has %q, answering %q", c.DocText(), answers(c))
		}
	})
}

// A save was refused, and the field closes before it is tried again: it is tried then, and
// what is open of the same draft goes on trying.
func TestFieldClosedAfterARefusal(t *testing.T) {
	soonDrafts(t)
	least := draftRetryMin
	draftRetryMin = time.Hour
	t.Cleanup(func() { draftRetryMin = least })
	for _, other := range []bool{false, true} {
		t.Run(fmt.Sprintf("another is open %v", other), func(t *testing.T) {
			e := newRefusals(t)
			var no atomic.Bool
			no.Store(true)
			e.fs.SetHook(func(method string, f url.Values) (any, bool) {
				if method == "drafts.create" && no.Load() {
					return map[string]any{"ok": false, "error": "internal_error"}, true
				}
				return nil, false
			})
			t.Cleanup(func() { e.fs.SetHook(nil) })
			a := New(e.h, e.ch, "")
			t.Cleanup(a.Close)
			e.frame(a)
			a.ed.InsertText("segue o contrato")
			e.until(t, "it was never refused", a, func() bool { return a.dsync.synced == unsyncedVer })
			if other {
				b := New(e.h, e.ch, "")
				t.Cleanup(b.Close)
				b.dsync.timer.Stop() // it has only to go on with what the first was to do
				b.dsync.synced = b.ed.Version()
			}
			no.Store(false)
			a.Close() // not Quit, which closes the other too
			for end := time.Now().Add(3 * time.Second); len(e.fs.LiveDrafts()) == 0 && time.Now().Before(end); {
				time.Sleep(5 * time.Millisecond)
			}
			if ds := e.fs.LiveDrafts(); len(ds) != 1 {
				t.Errorf("there are %d drafts", len(ds))
			}
		})
	}
}
