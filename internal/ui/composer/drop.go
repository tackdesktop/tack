package composer

import (
	"context"
	"os"
	"path/filepath"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/i18n"
)

// Files dropped on a pane from the OS (Gio patch 11's FileDropEvent; the
// ui root's drop_overlay.go picks the pane). Slack's FileDragDrop.onDrop
// (boot-shared oCSS): a plain drop is uploadDraftFiles, the files join the
// pane's draft; with Shift held it is uploadFiles with shareData, the
// files go to the conversation at once and the draft stays as it is.

// AttachPaths attaches files from disk to the draft, as the + menu's
// "Upload from your computer" does with what it picked. The files are
// read off the UI goroutine.
func (c *Composer) AttachPaths(paths []string) {
	if len(paths) == 0 {
		return
	}
	go c.att.addPaths(paths)
	c.Focus()
}

// SharePaths uploads files from disk straight to the conversation (Shift
// held on the drop: "Hold Shift to share immediately"), with no message
// text. Files over Slack's limits are refused with the composer's toasts.
func (c *Composer) SharePaths(paths []string) {
	if len(paths) == 0 || c.api.a == nil {
		return
	}
	ch, ts, limit := c.ch, c.ts, c.api.a.ShareLimit()
	go func() {
		files := dropReadFiles(paths, c.att.most(), c.att.toast)
		if len(files) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		if _, err := c.api.upload(ctx, core.UploadOpts{Channel: ch, ThreadTS: ts, Files: files}); err != nil {
			c.att.toast(i18n.F("Couldn’t upload: {error}", "error", err.Error()))
		}
	}()
}

// dropReadFiles reads dropped files into memory with the attach limits
// (10 files, most bytes each, 1 GB together); toast says why a file is skipped.
func dropReadFiles(paths []string, most int64, toast func(string)) []core.UploadFile {
	var files []core.UploadFile
	var total int64
	for _, p := range paths {
		name := filepath.Base(p)
		st, err := os.Stat(p)
		if err != nil {
			toast(i18n.F("Couldn’t read {name}: {error}", "name", name, "error", err.Error()))
			continue
		}
		if st.IsDir() {
			toast(i18n.F("{name} is a folder. Only files can be uploaded.", "name", name))
			continue
		}
		if err := attCheckAdd(len(files), total, st.Size(), most); err != nil {
			toast(attRejectText(name, err, most))
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			toast(i18n.F("Couldn’t read {name}: {error}", "name", name, "error", err.Error()))
			continue
		}
		name = attCleanName(name)
		files = append(files, core.UploadFile{Name: name, Title: name, Data: data})
		total += int64(len(data))
	}
	return files
}
