package views

import (
	"context"
	"image"
	"net/url"
	"testing"
	"time"

	"gioui.org/layout"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/composer"
)

// A draft with a file is scheduled, and sent, in the time its file takes: the page doesn't say
// that it failed while it goes on.
func TestDraftsFilesTakeTheirTime(t *testing.T) {
	limit := draftsWrite
	draftsWrite = 100 * time.Millisecond
	t.Cleanup(func() { draftsWrite = limit })
	app, fs := vkFake(t, func(method string, f url.Values) (any, bool) {
		if method == "drafts.update" && f.Get("date_scheduled") > "0" || method == "files.share" {
			time.Sleep(400 * time.Millisecond)
		}
		if method == "files.share" {
			return map[string]any{"ok": true}, true
		}
		return nil, false
	})
	app.NotSlack = true
	for i, what := range []string{"scheduled", "sent"} {
		id := "F0PATIENT" + string(rune('0'+i))
		fs.KeepFileOf(slack.File{ID: id, Name: "filme.mp4", Size: 9 << 20})
		dr, err := app.SaveDraft(context.Background(), core.DraftOpts{Channel: app.S.ConvIDs()[0], Text: "segue", FileIDs: []string{id}})
		if err != nil {
			t.Fatal(err)
		}
		d := NewDrafts(newKBHost(app, false))
		e := &vaEnv{size: image.Pt(1000, 900)}
		e.draw = func(gtx layout.Context) { d.Layout(gtx) }
		e.until(t, "the draft", func() bool { return d.findDraft(dr.ID) != nil })
		if what == "sent" {
			d.sendDraft(d.findDraft(dr.ID))
		} else {
			d.scheduleDraft(d.findDraft(dr.ID), time.Now().Add(time.Hour))
		}
		var done []draftsDone
		for range 1000 { // no frame, which would take it
			d.mu.Lock()
			done = d.done
			d.mu.Unlock()
			if len(done) > 0 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if len(done) != 1 || done[0].err != nil {
			t.Errorf("%s: %+v", what, done)
		}
	}
}

// One that is deleted, or whose schedule is cancelled, while its file is on its way waits for
// it, and the page doesn't say that it failed.
func TestDraftsWaitForTheirFiles(t *testing.T) {
	limit := draftsWrite
	draftsWrite = 100 * time.Millisecond
	t.Cleanup(func() { draftsWrite = limit })
	app, fs := vkFake(t, func(method string, f url.Values) (any, bool) {
		if method == "drafts.delete" || method == "drafts.update" && f.Get("date_scheduled") == "0" {
			time.Sleep(400 * time.Millisecond)
		}
		return nil, false
	})
	app.NotSlack = true
	for i, what := range []string{"deleted", "deleted with others", "cancelled"} {
		id := "F0WAITS" + string(rune('0'+i))
		fs.KeepFileOf(slack.File{ID: id, Name: "filme.mp4", Size: 9 << 20})
		dr, err := app.SaveDraft(context.Background(), core.DraftOpts{Channel: app.S.ConvIDs()[0], Text: "segue", FileIDs: []string{id}})
		if err == nil && what == "cancelled" {
			_, err = app.RescheduleMessage(context.Background(), dr.ID, time.Now().Add(time.Hour).Unix())
		}
		if err != nil {
			t.Fatal(err)
		}
		d := NewDrafts(newKBHost(app, false))
		e := &vaEnv{size: image.Pt(1000, 900)}
		e.draw = func(gtx layout.Context) { d.Layout(gtx) }
		e.until(t, "the draft", func() bool { return d.findDraft(dr.ID) != nil })
		switch what {
		case "deleted":
			d.deleteDraft(d.findDraft(dr.ID))
		case "cancelled":
			d.unscheduleDraft(d.findDraft(dr.ID))
		default:
			d.selected[dr.ID] = true
			d.deleteSelected()
		}
		var done []draftsDone
		for range 1000 { // no frame, which would take it
			d.mu.Lock()
			done = d.done
			d.mu.Unlock()
			if len(done) > 0 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if len(done) != 1 || done[0].err != nil {
			t.Errorf("%s: %+v", what, done)
		}
	}
}

// What the page does with a draft leaves its conversation's field without it at once, and a
// change is in the field as it is saved.
func TestDraftsLeaveTheirField(t *testing.T) {
	app, _ := vkFake(t, nil)
	app.NotSlack = true
	ch := app.S.ConvIDs()[0]
	h := newKBHost(app, false)
	for _, what := range []string{"deleted", "deleted with others", "sent", "scheduled", "changed"} {
		c := composer.New(h, ch, "")
		f := &vaEnv{size: image.Pt(900, 300)}
		f.draw = func(gtx layout.Context) { c.Layout(gtx) }
		f.until(t, "the field", func() bool { return true })
		c.InsertText("segue o contrato")
		f.until(t, "its draft", func() bool { return composer.AttachedDraftID(ch) != "" })
		id := composer.AttachedDraftID(ch)
		d := NewDrafts(h)
		e := &vaEnv{size: image.Pt(1000, 900)}
		e.draw = func(gtx layout.Context) { d.Layout(gtx) }
		e.until(t, "the draft", func() bool { return d.findDraft(id) != nil })
		want := ""
		switch dr := d.findDraft(id); what {
		case "deleted":
			d.deleteDraft(dr)
		case "deleted with others":
			d.selected[id] = true
			d.deleteSelected()
		case "sent":
			d.sendDraft(dr)
		case "scheduled":
			d.scheduleDraft(dr, time.Now().Add(time.Hour))
		default:
			d.startEdit(dr)
			d.edit.ed.InsertText("Oi, ")
			want = d.edit.ed.Doc().Mrkdwn()
			d.saveEdit()
		}
		if got := c.DocText(); got != "" {
			t.Errorf("%s: the field still has %q", what, got)
		}
		e.until(t, "the end of it", func() bool { return d.edit == nil && (len(d.gone) == 0 || d.findDraft(id) == nil) })
		f.until(t, what+": what the field should have", func() bool { return c.DocText() == want })
		c.Close()
		if want != "" && composer.AttachedDraftID(ch) != id {
			t.Errorf("%s: the field saves in %q", what, composer.AttachedDraftID(ch))
		}
	}
}
