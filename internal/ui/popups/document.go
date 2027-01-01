package popups

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/applog"
	"github.com/some-du6e/clack/internal/desktop"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/richtext"
)

// Document, set by the ui root when the workspace isn't Slack's, reads a file
// that is a link there: a document kept in the company's storage.
var Document func(ctx context.Context, link string) ([]byte, error)

// quickLook shows a file in a panel of the system's (a var for tests).
var quickLook = desktop.QuickLook

func ownText(en, pt string) string {
	if strings.HasPrefix(i18n.Locale(), "pt") {
		return pt
	}
	return en
}

// linked reports a file only Document can read.
func linked(h Host, f *richtext.File) bool {
	return Document != nil && h.Core() != nil && h.Core().NotSlack && f != nil && f.IsExternal && f.ExternalType == "onedrive" && f.URL != ""
}

func canLook(h Host, f *richtext.File) bool {
	return desktop.HasQuickLook && Document != nil && h.Core() != nil && f != nil && (linked(h, f) || f.Download != "")
}

// previews is where the file being looked at is. It stays until the next one,
// or the next start: the panel can hand it to another app.
func previews() string { return filepath.Join(os.TempDir(), "tack-preview") }

// ForgetPreviews deletes the file looked at last.
func ForgetPreviews() { _ = os.RemoveAll(previews()) }

// stored reports an address only Document can read.
func stored(h Host, link string) bool {
	return Document != nil && h.Core().InStorage(link)
}

func documentBytes(ctx context.Context, h Host, f *richtext.File) ([]byte, error) {
	if linked(h, f) {
		return Document(ctx, f.URL)
	}
	return fetchBytes(ctx, h, h.Core().FileDownloadURL(f.Download), true)
}

func fileName(f *richtext.File) string {
	if f.Name != "" {
		return f.Name
	}
	return f.Title
}

// document reads f and gives it to keep, off the UI goroutine.
func document(h Host, f *richtext.File, keep func(data []byte) error) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		data, err := documentBytes(ctx, h, f)
		if err == nil {
			err = keep(data)
		}
		if err != nil {
			applog.Debugf("popups: document: %v", err)
			h.Toast(noDocument())
		}
		h.Invalidate()
	}()
}

func noDocument() string {
	return ownText("Couldn’t get the file here. Open it in the browser.", "Não deu para trazer o arquivo. Abra no navegador.")
}

// LookAt shows f in Quick Look; false when that can't be done here.
func LookAt(h Host, f *richtext.File) bool {
	if !canLook(h, f) {
		return false
	}
	document(h, f, func(data []byte) error {
		ForgetPreviews()
		if err := os.Mkdir(previews(), 0o700); err != nil {
			return err
		}
		p, err := lbSaveIn(previews(), fileName(f), f.URL, data)
		if err == nil {
			quickLook(p)
		}
		return err
	})
	return true
}

// saveLinked puts a linked file in the download folder.
func saveLinked(h Host, f *richtext.File) {
	document(h, f, func(data []byte) error {
		p, err := lbSave(fileName(f), f.URL, data)
		if errors.Is(err, ErrDownloadCanceled) {
			return nil
		}
		if err == nil {
			h.Toast(ownText("Saved to ", "Salvo em ") + p)
		}
		return err
	})
}

// lookItem is Quick Look in a file's menus.
func lookItem(h Host, f *richtext.File) MenuItem {
	if !canLook(h, f) {
		return MenuItem{}
	}
	return MenuItem{Label: ownText("Quick Look", "Visualização rápida"), Do: func() { LookAt(h, f) }}
}
