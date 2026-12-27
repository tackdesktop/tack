package popups

import (
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/desktop"
	"github.com/some-du6e/clack/internal/fakeslack"
	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/store"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// A document that is a link shows in Quick Look and downloads, through the
// service; Slack's own files and workspaces are as they were.
func TestLinkedDocument(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	saved := t.TempDir()
	oldDir, oldLook := ChooseDownloadDir, quickLook
	looked := make(chan string, 1)
	ChooseDownloadDir = func() (string, bool, error) { return saved, true, nil }
	quickLook = func(p string) { looked <- p }
	fails := false
	Document = func(_ context.Context, link string) ([]byte, error) {
		if fails || link != "https://acme.sharepoint.com/a" {
			return nil, errors.New("gone")
		}
		return []byte("content"), nil
	}
	t.Cleanup(func() { ChooseDownloadDir, quickLook, Document = oldDir, oldLook, nil })
	srv, err := fakeslack.Start(fakeslack.Small)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	h := &tzHost{a: core.New(slack.New(srv.Creds()), store.New("")), th: theme.New(false)}
	h.a.NotSlack = true
	f := &richtext.File{ID: "F1", Name: "plan.pdf", Type: "pdf", Mode: "external", IsExternal: true, ExternalType: "onedrive", URL: "https://acme.sharepoint.com/a", Permalink: "https://acme.sharepoint.com/a"}
	toast := func(want string) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			h.mu.Lock()
			all := strings.Join(h.toasts, "\n")
			h.mu.Unlock()
			if strings.Contains(all, want) {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("no %q in %q", want, all)
			}
		}
	}
	DownloadFile(h, f)
	toast(saved)
	if got, err := os.ReadFile(filepath.Join(saved, "plan.pdf")); string(got) != "content" {
		t.Errorf("%q %v", got, err)
	}
	if !desktop.HasQuickLook {
		return
	}
	at := image.Pt(1, 1)
	if got := ctxLabels(NewFileMenu(h, at, core.Message{Channel: "C1", TS: "1.2"}, f)); !strings.HasPrefix(got, "Quick Look|-|") {
		t.Errorf("menu %q", got)
	}
	browser := false
	OpenFileCard(h, f, func(string) { browser = true })
	p := <-looked
	if filepath.Dir(p) != previews() || filepath.Base(p) != "plan.pdf" || browser {
		t.Errorf("%q, browser %v", p, browser)
	}
	fails = true
	LookAt(h, f)
	toast("Open it in the browser")
	ForgetPreviews()
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Errorf("the file stayed: %v", err)
	}

	h.a.NotSlack = false
	OpenFileCard(h, f, func(string) { browser = true })
	if !browser || linked(h, f) {
		t.Error("Slack's own went another way")
	}
}
