package demo

import (
	"log"
	"slices"
	"time"

	"github.com/some-du6e/clack/internal/fakeslack"
	"github.com/some-du6e/clack/internal/slack"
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

var (
	// draftFiles is how much of them is kept, in all.
	draftFiles int64 = 1 << 30
	// giveBack is how long a file stays once no draft has it. A message that is sent
	// leaves its draft at once, and gives it back when it fails: longer than any sending.
	giveBack = 90 * time.Minute
)

// keptDraft is a draft in the viewer's state.
type keptDraft struct {
	fakeslack.Draft
	Files []fakeslack.KeptFile `json:"files,omitempty"`
	// Going is the service's name for a message that was on its way, and Users who was in
	// its conversation (custom_going.go).
	Going string   `json:"going,omitempty"`
	Users []string `json:"users,omitempty"`
}

// OwnFiles is what a Remote that keeps scheduled messages may also say of a file it has in
// one, so that it can be sent in another run.
type OwnFiles interface {
	// FileSaid is that, "" for a file it doesn't know.
	FileSaid(id string) string
	// FileAgain has f be the file that said was of, and returns it as it is in this run.
	FileAgain(f slack.File, said string) slack.File
}

func (w *World) ownFiles() (OwnFiles, bool) {
	if w.custom == nil {
		return nil, false
	}
	r, ok := w.custom.Remote.(OwnFiles)
	return r, ok
}

func (w *World) saidOf(id string) string {
	if r, ok := w.ownFiles(); ok {
		return r.FileSaid(id)
	}
	return ""
}

func (w *World) noteDraft(d fakeslack.Draft) keptDraft {
	k := keptDraft{Draft: d}
	for _, id := range d.FileIDs {
		f, ok := w.fs.File(id)
		switch {
		case !ok:
		case f.Kept != nil:
			if said := w.saidOf(id); said != "" {
				k.Files = append(k.Files, fakeslack.KeptFile{Name: f.Name, Own: f.Kept, Said: said})
			}
		case f.At() != "":
			k.Files = append(k.Files, f.Note())
		}
	}
	k.FileIDs = nil // they are of this run
	return k
}

func (w *World) keepDraft(k keptDraft) {
	k.FileIDs = nil
	for _, f := range k.Files {
		if f.Own != nil {
			if r, ok := w.ownFiles(); ok {
				k.FileIDs = append(k.FileIDs, w.keepFiles([]slack.File{r.FileAgain(*f.Own, f.Said)})...)
			}
			continue
		}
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
	if k.Going != "" {
		w.hold(k.Draft, k.Users, k.Going)
		return
	}
	w.fs.KeepDraft(k.Draft)
}

func (w *World) fileStore() FileStore {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.files
}

// KeepFiles has the files of drafts be in s, or nowhere but here when it is nil. The ones
// of an earlier run that aren't there are gone. Until it is called they are only noted:
// State has them as they were.
func (w *World) KeepFiles(s FileStore) {
	w.mu.Lock()
	w.files = s
	w.mu.Unlock()
	lost := func(f fakeslack.UploadedFile) bool { return f.At() != "" && (s == nil || !s.Has(f.At())) }
	w.fs.DropFiles(lost)
	w.dropHeld(lost)
	w.TidyFiles()
}

// LeaveFiles stops keeping them: those there are last until the app closes, the ones of a
// message that is scheduled, or on its way, too.
func (w *World) LeaveFiles() {
	if w.fileStore() == nil { // what is only noted is gone: KeepFiles
		return
	}
	for id := range w.fs.KeptFiles() {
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
	left := draftFiles
	for id := range w.fs.KeptFiles() {
		if f, ok := w.fs.File(id); ok {
			left -= f.Size
		}
	}
	var loose []fakeslack.UploadedFile
	for _, id := range w.draftFiles() {
		if f, ok := w.fs.File(id); ok && f.At() == "" && f.Completed && f.Kept == nil {
			loose = append(loose, f)
		}
	}
	slices.Reverse(loose) // the last ones first, when not all of them fit in what is left
	over := 0
	for _, f := range loose {
		if f.Size > left {
			over++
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
		left -= f.Size
		w.fs.FileKept(f.ID, at)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if over != w.over {
		w.over = over
		log.Printf("demo: %d files of drafts are over what is kept", over)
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
		return ok && f.Completed && f.At() == "" && f.Kept == nil
	})
}

// TidyFiles deletes those no draft has had for a while. Call it once State is written.
func (w *World) TidyFiles() {
	s := w.fileStore()
	if s == nil {
		return
	}
	used := map[string]bool{}
	for _, d := range w.fs.KeptDrafts() { // a scheduled one too: it can be a draft again
		for _, id := range d.FileIDs {
			used[id] = true
		}
	}
	ways, _ := w.waysOut()
	for _, g := range append(ways, w.heldOut()...) {
		for _, id := range g.draft.FileIDs {
			used[id] = true
		}
	}
	kept, now := w.fs.KeptFiles(), time.Now()
	var at, gone []string
	w.mu.Lock()
	for id := range w.unused {
		if used[id] || kept[id] == "" {
			delete(w.unused, id)
		}
	}
	for id, where := range kept {
		if since, ok := w.unused[id]; !used[id] && !ok {
			if w.unused == nil {
				w.unused = map[string]time.Time{}
			}
			w.unused[id] = now
		} else if !used[id] && now.Sub(since) > giveBack {
			delete(w.unused, id)
			gone = append(gone, id)
			continue
		}
		at = append(at, where)
	}
	w.mu.Unlock()
	for _, id := range gone {
		w.fs.FileGone(id)
	}
	s.Only(at)
}

// draftFiles are the files of the drafts that are kept here, by id. What is on its way is
// one only when the app closes: before, it is about to be nobody's.
func (w *World) draftFiles() (ids []string) {
	for _, d := range w.fs.KeptDrafts() {
		if d.DateScheduled == 0 { // those are the service's
			ids = append(ids, d.FileIDs...)
		}
	}
	w.mu.Lock()
	leaving := w.leaving
	w.mu.Unlock()
	if leaving {
		ways, _ := w.waysOut()
		for _, g := range ways {
			ids = append(ids, g.draft.FileIDs...)
		}
	}
	for _, g := range w.heldOut() {
		ids = append(ids, g.draft.FileIDs...)
	}
	return ids
}
