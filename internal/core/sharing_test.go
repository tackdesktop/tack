package core

import (
	"context"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/fakeslack"
)

// Slack has the files by the time they are shared. Another service gets them meanwhile:
// that is waited for longer than any other request.
func TestSharingWaits(t *testing.T) {
	share := func(notSlack bool) error {
		fs, a := dlFake(t)
		a.NotSlack = notSlack
		a.C.HTTP.Timeout = 300 * time.Millisecond
		p, err := a.PrepareUpload(context.Background(), UploadFile{Name: "a.txt", Title: "a.txt", Data: []byte("a")}, nil)
		if err != nil {
			t.Fatal(err)
		}
		fs.SetFault("files.share", fakeslack.Fault{Delay: time.Second})
		_, err = a.Upload(context.Background(), UploadOpts{Channel: fs.ChannelIDs()[1], Prepared: []PreparedUpload{p}})
		return err
	}
	if err := share(true); err != nil {
		t.Errorf("another service took a second, and it failed: %v", err)
	}
	if err := share(false); err == nil {
		t.Error("Slack was waited for as well")
	}
}
