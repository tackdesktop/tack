package core

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/slack"
)

// A file kept in the company's storage downloads as Slack's do: as it comes, and
// on from where the network let go. Slack's own workspaces never ask there.
func TestStoredDownload(t *testing.T) {
	delay := downloadResumeDelay
	downloadResumeDelay = time.Millisecond
	t.Cleanup(func() { downloadResumeDelay = delay })
	_, a := dlFake(t)
	const link = "https://acme.sharepoint.com/sites/x/demo.mp4"
	film := strings.Repeat("0123456789", 20)
	var mu sync.Mutex
	var asked []int64
	gone := false
	a.Stored = func(_ context.Context, at string, off int64) (io.ReadCloser, slack.RangeInfo, error) {
		mu.Lock()
		defer mu.Unlock()
		if gone || at != link {
			return nil, slack.RangeInfo{Total: -1}, errors.New("gone")
		}
		asked = append(asked, off)
		body := io.Reader(strings.NewReader(film[off:]))
		if len(asked) == 1 {
			body = io.MultiReader(strings.NewReader(film[:70]), iotest.ErrReader(errors.New("reset")))
		}
		return io.NopCloser(body), slack.RangeInfo{Status: 206, Start: off, Total: int64(len(film)), Seekable: true, ETag: `"1"`}, nil
	}
	dir := t.TempDir()
	start := func(id string) {
		a.Downloads().Start(DownloadRequest{ID: id, URL: link, File: richtext.File{ID: id, Name: "demo.mp4", URL: link}, Dir: func(context.Context) (string, error) { return dir, nil }})
	}
	if a.InStorage(link) {
		t.Fatal("a workspace of Slack's reads there")
	}
	start("F0")
	dlWait(t, a, "F0", 5*time.Second, func(_ Download, ok bool) bool { return !ok })
	a.NotSlack = true
	for _, other := range []string{"http://acme.sharepoint.com/x", "https://acme.sharepoint.com.evil.example/x", "https://a@acme.sharepoint.com/x", "https://files.slack.com/x", ""} {
		if a.InStorage(other) {
			t.Errorf("%s is in the storage", other)
		}
	}
	start("F1")
	d := dlWait(t, a, "F1", 10*time.Second, inState(DownloadCompleted))
	got, err := os.ReadFile(d.Path)
	if err != nil || string(got) != film || filepath.Base(d.Path) != "demo.mp4" {
		t.Errorf("%s: %d bytes, %v", d.Path, len(got), err)
	}
	mu.Lock()
	if !slices.Equal(asked, []int64{0, 70}) {
		t.Errorf("asked from %v", asked)
	}
	gone = true
	mu.Unlock()
	start("F2")
	dlWait(t, a, "F2", 5*time.Second, func(_ Download, ok bool) bool { return !ok })
	if names := dirNames(t, dir); len(names) != 1 {
		t.Errorf("left %v", names)
	}
}
