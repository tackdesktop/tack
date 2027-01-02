package core

import (
	"context"
	"strings"
	"testing"
)

// A draft's table and GIFs are in its attachments: they go with the message, and stay as it
// is no longer scheduled.
func TestDraftAttachments(t *testing.T) {
	a, f := testApp(t)
	const words = `"blocks":[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"veja"}]}]}],"attachments":[{"blocks":[{"type":"table","rows":[[{"type":"raw_text","text":"Rota"}]]}]}],"destinations":[{"channel_id":"C1"}]`
	f.reply["drafts.list"] = `{"ok":true,"drafts":[{"id":"Dr1",` + words + `,"file_ids":[]},{"id":"Dr2","date_scheduled":4000000000,` + words + `,"file_ids":[]}]}`
	f.reply["chat.postMessage"] = `{"ok":true,"channel":"C1","ts":"1700000001.000100","message":{"ts":"1700000001.000100","text":"veja"}}`
	f.reply["drafts.update"] = `{"ok":true,"draft":{"id":"Dr2"}}`
	f.reply["drafts.delete"] = `{"ok":true}`
	ctx := context.Background()
	if _, err := a.SendDraft(ctx, "Dr1"); err != nil || !strings.Contains(f.last("chat.postMessage").Get("attachments"), "Rota") {
		t.Errorf("sent without it: %v, %v", err, f.last("chat.postMessage"))
	}
	if _, err := a.UnscheduleDraft(ctx, "Dr2"); err != nil || !strings.Contains(f.last("drafts.update").Get("attachments"), "Rota") {
		t.Errorf("a draft again without it: %v, %v", err, f.last("drafts.update"))
	}
}

// A draft whose attachments are null has none: sent with its file, it is gone.
func TestDraftNoAttachments(t *testing.T) {
	a, f := testApp(t)
	f.reply["drafts.list"] = `{"ok":true,"drafts":[{"id":"Dr1","blocks":[],"attachments":null,"destinations":[{"channel_id":"C1"}],"file_ids":["F1"],"files":[{"id":"F1","name":"a.txt","size":1}]}]}`
	f.reply["files.share"] = `{"ok":true,"file_msg_ts":"1700000001.000100"}`
	f.reply["drafts.update"] = `{"ok":true,"draft":{"id":"Dr1"}}`
	f.reply["drafts.delete"] = `{"ok":true}`
	if _, err := a.SendDraft(context.Background(), "Dr1"); err != nil {
		t.Fatal(err)
	}
	if f.last("drafts.delete").Get("draft_id") != "Dr1" || f.last("drafts.update") != nil {
		t.Errorf("an empty one is left: %v", f.last("drafts.update"))
	}
}
