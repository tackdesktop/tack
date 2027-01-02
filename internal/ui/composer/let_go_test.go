package composer

import (
	"context"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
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
