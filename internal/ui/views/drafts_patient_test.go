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
