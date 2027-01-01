package demo

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/fakeslack"
)

type memFiles map[string][]byte

func (m memFiles) Put(b []byte) (string, error) {
	at := fmt.Sprint("at", len(m))
	m[at] = b
	return at, nil
}
func (m memFiles) Get(at string) []byte   { return m[at] }
func (m memFiles) Cover(at string) []byte { return nil }
func (m memFiles) Has(at string) bool     { return m[at] != nil }
func (m memFiles) Only(at []string) {
	for k := range m {
		if !slices.Contains(at, k) {
			delete(m, k)
		}
	}
}

// What is kept of the files of drafts: as much as there is room for, and for a while
// after no draft has them.
func TestDraftFilesKept(t *testing.T) {
	most, wait := draftFiles, giveBack
	t.Cleanup(func() { draftFiles, giveBack = most, wait })
	w := newTestWorld(t).w
	draft := func(size int) (draft, file string) {
		b := []byte(strings.Repeat("x", size))
		id := w.fs.KeepFile(fakeslack.KeptFile{Name: "a", Size: int64(size)}, func() []byte { return b }, nil)
		return w.fs.KeepDraft(fakeslack.Draft{FileIDs: []string{id}}), id
	}
	kept := func(id string) bool { f, _ := w.fs.File(id); return f.At() != "" }
	on := memFiles{}
	w.KeepFiles(on)
	draftFiles = 100
	store := func() {
		t.Helper()
		if err := w.StoreFiles(); err != nil {
			t.Fatal(err)
		}
	}
	_, a := draft(60)
	store()
	_, b := draft(30)
	_, c := draft(50) // no room for both, nor for it
	_, d := draft(5)
	store()
	if !kept(a) || !kept(b) || kept(c) || !kept(d) || !w.LooseFiles() {
		t.Errorf("kept %v %v %v %v, loose %v", kept(a), kept(b), kept(c), kept(d), w.LooseFiles())
	}
	draftFiles = 200
	store()
	if !kept(c) || w.LooseFiles() || len(on) != 4 {
		t.Errorf("with room: %v, loose %v, %d", kept(c), w.LooseFiles(), len(on))
	}

	e, f := draft(7)
	store()
	w.fs.DraftSent(e)
	w.TidyFiles()
	w.TidyFiles()
	if !kept(f) || len(on) != 5 {
		t.Errorf("a draft that is being sent: %v, %d", kept(f), len(on))
	}
	g := w.fs.KeepDraft(fakeslack.Draft{FileIDs: []string{f}}) // it failed
	w.TidyFiles()
	giveBack = 0
	w.TidyFiles()
	if !kept(f) {
		t.Error("the draft of a message that failed lost its file")
	}
	w.fs.DraftSent(g)
	w.TidyFiles()
	time.Sleep(time.Millisecond)
	w.TidyFiles()
	if kept(f) || len(on) != 4 {
		t.Errorf("after a while: %v, %d", kept(f), len(on))
	}
}

// Who stops keeping them on the disk loses none of those of this run: of a message that is
// scheduled, or on its way.
func TestDraftFilesLeft(t *testing.T) {
	w := newTestWorld(t).w
	on := memFiles{}
	w.KeepFiles(on)
	file := func(d fakeslack.Draft) (draft, file string) {
		at, err := on.Put([]byte("the bytes"))
		if err != nil {
			t.Fatal(err)
		}
		id := w.fs.KeepFile(fakeslack.KeptFile{Name: "a", Size: 9, At: at}, func() []byte { return w.fileStore().Get(at) }, nil)
		d.FileIDs = []string{id}
		return w.fs.KeepDraft(d), id
	}
	later, a := file(fakeslack.Draft{DateScheduled: time.Now().Add(time.Hour).Unix()})
	going, b := file(fakeslack.Draft{})
	_, c := file(fakeslack.Draft{})
	w.fs.DraftSent(going)
	w.LeaveFiles()
	w.KeepFiles(nil)
	for _, id := range []string{a, b, c} {
		if f, _ := w.fs.File(id); string(f.Data()) != "the bytes" {
			t.Errorf("%s has %q", id, f.Data())
		}
	}
	there := func() (out []string) {
		for _, d := range w.fs.KeptDrafts() {
			out = append(out, d.ID)
		}
		return out
	}
	if !slices.Contains(there(), later) || len(there()) != 2 {
		t.Errorf("the drafts: %v", there())
	}

	// a file that is gone doesn't take a message that is scheduled with it
	w.fs.DropFiles(func(fakeslack.UploadedFile) bool { return true })
	if got := there(); len(got) != 1 || got[0] != later {
		t.Errorf("without the files: %v", got)
	}
}
