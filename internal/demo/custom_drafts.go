package demo

import (
	"slices"

	"github.com/some-du6e/clack/internal/fakeslack"
)

// The files of drafts, from one run to the next: what was attached and not sent, as a
// clip that was recorded, is there again with what was written.

// FileStore keeps bytes under a name it gives.
type FileStore interface {
	Put(data []byte) (at string, err error)
	Get(at string) []byte
	// Cover is the picture a video is shown with, nil when there is none.
	Cover(at string) []byte
	Has(at string) bool
	// Only deletes all but these.
	Only(at []string)
}

// draftFiles is how much of them is kept, in all.
const draftFiles = 500 << 20

// keptDraft is a draft in the viewer's state.
type keptDraft struct {
	fakeslack.Draft
	Files []fakeslack.KeptFile `json:"files,omitempty"`
}

func (w *World) noteDraft(d fakeslack.Draft) keptDraft {
	k := keptDraft{Draft: d}
	for _, id := range d.FileIDs {
		if f, ok := w.fs.File(id); ok && f.At() != "" {
			k.Files = append(k.Files, f.Note())
		}
	}
	k.FileIDs = nil // they are of this run
	return k
}

func (w *World) keepDraft(k keptDraft) {
	k.FileIDs = nil
	for _, f := range k.Files {
		from := func(get func(FileStore, string) []byte) func() []byte {
			return func() []byte {
				if s := w.fileStore(); s != nil {
					return get(s, f.At)
				}
				return nil
			}
		}
		k.FileIDs = append(k.FileIDs, w.fs.KeepFile(f, from(FileStore.Get), from(FileStore.Cover)))
	}
	w.fs.KeepDraft(k.Draft)
}

func (w *World) fileStore() FileStore {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.files
}

// KeepFiles has the files of drafts be in s, or nowhere but here when it is nil. The ones
// of an earlier run that aren't there are gone.
func (w *World) KeepFiles(s FileStore) {
	w.mu.Lock()
	w.files = s
	w.mu.Unlock()
	w.fs.DropFiles(func(f fakeslack.UploadedFile) bool { return f.At() != "" && (s == nil || !s.Has(f.At())) })
	if s != nil {
		s.Only(w.filesAt())
	}
}

// LeaveFiles stops keeping them: those of the drafts there are last until the app closes.
func (w *World) LeaveFiles() {
	if w.fileStore() == nil { // what is only noted is gone: KeepFiles
		return
	}
	for _, id := range w.draftFiles() {
		w.fs.FileKept(id, "")
	}
	w.mu.Lock()
	w.files = nil
	w.mu.Unlock()
}

// StoreFiles keeps those that aren't yet. Call it before State.
func (w *World) StoreFiles() error {
	s := w.fileStore()
	if s == nil {
		return nil
	}
	left := int64(draftFiles)
	for _, id := range w.draftFiles() {
		f, ok := w.fs.File(id)
		if left -= f.Size; !ok || !f.Completed || f.At() != "" || left < 0 {
			continue
		}
		data := f.Data()
		if len(data) == 0 {
			continue
		}
		at, err := s.Put(data)
		if err != nil {
			return err
		}
		w.fs.FileKept(id, at)
	}
	return nil
}

// LooseFiles reports whether a draft has a file that only this run has.
func (w *World) LooseFiles() bool {
	if w.fileStore() == nil {
		return false
	}
	return slices.ContainsFunc(w.draftFiles(), func(id string) bool {
		f, ok := w.fs.File(id)
		return ok && f.Completed && f.At() == ""
	})
}

// TidyFiles deletes those no draft has anymore. Call it once State is written.
func (w *World) TidyFiles() {
	if s := w.fileStore(); s != nil {
		s.Only(w.filesAt())
	}
}

// draftFiles are the files of the drafts that are kept here, by id.
func (w *World) draftFiles() (ids []string) {
	for _, d := range w.fs.KeptDrafts() {
		if d.DateScheduled == 0 { // those are the service's
			ids = append(ids, d.FileIDs...)
		}
	}
	return ids
}

func (w *World) filesAt() (at []string) {
	for _, id := range w.draftFiles() {
		if f, ok := w.fs.File(id); ok && f.At() != "" {
			at = append(at, f.At())
		}
	}
	return at
}
