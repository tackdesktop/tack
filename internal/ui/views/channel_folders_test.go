package views

import (
	"context"
	"errors"
	"image"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/layout"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/fakeslack"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// folderAsks is a channel's folder as the test has it, and what was asked of it.
type folderAsks struct {
	mu   sync.Mutex
	asks []core.FolderAsk
	fail bool
}

func (f *folderAsks) read(_ context.Context, q core.FolderAsk) (out []core.FolderEntry, next, web string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asks = append(f.asks, q)
	if f.fail {
		return nil, "", "", errors.New("no")
	}
	add := func(id, name string, inside int) {
		e := core.FolderEntry{ID: id, Folder: inside >= 0, Inside: inside, File: slack.File{ID: "F" + id, Name: name, Title: name, Filetype: "docx",
			User: fakeslack.SelfID, Mode: "external", IsExternal: true, ExternalType: "onedrive", URLPrivate: "https://x.example/" + id, Permalink: "https://x.example/" + id,
			Created: time.Now().Unix()}}
		if e.Folder {
			e.File.Filetype = "folder"
		}
		out = append(out, e)
	}
	switch {
	case q.Words != "":
		add("b2", "found in B", -1)
	case q.ID == "b":
		add("c", "C", 0)
		add("b1", "<b> & co.docx", -1)
	case q.ID == "c":
	case q.Next == "more":
		add("a2", "last", -1)
		add("a1", "first", -1) // a page can have again what the one before had
	default:
		add("b", "B", 2)
		for range 30 {
			add("x"+string(rune('A'+len(out))), "X", 1)
		}
		add("a1", "first", -1)
		next = "more"
	}
	return out, next, "https://x.example/all", nil
}

func (f *folderAsks) last() core.FolderAsk {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asks[len(f.asks)-1]
}
func (f *folderAsks) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.asks) }

func TestChannelFolders(t *testing.T) {
	v, h, e, _ := cfView(t, false)
	e.frame()
	if v.hasFolders() {
		t.Fatal("a Slack channel has folders")
	}
	f := &folderAsks{}
	h.app.Folder = f.read
	h.app.TeamOf = func(string) (string, bool, bool) { return "Team", true, true }
	names := func() string {
		var s []string
		for _, r := range v.rowsFor() {
			if r.kind == cfrFile {
				s = append(s, r.file.title())
			}
		}
		return strings.Join(slices.Compact(s), ",")
	}
	way := func() string {
		var s []string
		for _, p := range v.folders.way {
			s = append(s, p.name)
		}
		return strings.Join(s, "/")
	}
	shows := func(want, at string) {
		t.Helper()
		e.until(t, want, func() bool { return !v.folders.loading() && v.folders.taken && names() == want })
		if way() != at {
			t.Errorf("at %q, want %q", way(), at)
		}
	}
	p := hoverFind(t, e, &v.folders.kind, cfListY+5+14, 0, e.size.X)
	e.click(p)
	shows("B,X,first", "files-gallery")
	if v.folders.here().web != "https://x.example/all" {
		t.Errorf("the channel's own folder is at %q", v.folders.here().web)
	}
	if k := cfKinds(v.rowsFor()); k[1] != cfrWay || k[len(k)-1] != cfrPagination {
		t.Errorf("rows %v", k)
	}
	v.loadMore.Click()
	shows("B,X,first,last", "files-gallery")
	if k := cfKinds(v.rowsFor()); k[len(k)-1] == cfrPagination {
		t.Error("more is offered after the last page")
	}

	// into B by its row, from further down, and back to where the list was
	v.list.Position = layout.Position{First: 9, BeforeEnd: true}
	e.frame()
	was := v.list.Position.First
	v.openInFolder(&v.folders.items[0])
	shows("C,<b> & co.docx", "files-gallery/B")
	if q := f.last(); q.ID != "b" || v.list.Position.First != 0 {
		t.Errorf("asked %+v, list at %d", q, v.list.Position.First)
	}
	e.frame()
	top, ok, _ := v.kb.top(cfInFolder + "Fc")
	if !ok {
		t.Fatal("the folder's row isn't laid out")
	}
	e.click(image.Pt(e.size.X/2, cfListY+top+30))
	e.until(t, "C", func() bool { return way() == "files-gallery/B/C" && v.folders.taken })
	if r := v.rowsFor(); r[len(r)-1].kind != cfrEmpty {
		t.Errorf("an empty folder shows %v", cfKinds(r))
	}
	v.folders.way[0].crumb.Click()
	shows("B,X,first", "files-gallery")
	e.frame()
	if v.list.Position.First != was {
		t.Errorf("back at %d, left at %d", v.list.Position.First, was)
	}

	// a search is of the folder one is in, and a folder left behind takes the words with it
	v.openInFolder(&v.folders.items[0])
	shows("C,<b> & co.docx", "files-gallery/B")
	v.search.ed.SetText("found")
	v.runSearch("found")
	shows("found in B", "files-gallery/B")
	if q := f.last(); q.ID != "b" || q.Words != "found" {
		t.Errorf("searched %+v", q)
	}
	v.folders.way[0].crumb.Click()
	shows("B,X,first", "files-gallery")
	if v.query != "" || v.search.text() != "" || v.links.sort != core.ChannelFilesNewest {
		t.Errorf("the words stayed: %q %q, sort %q", v.query, v.search.text(), v.links.sort)
	}

	// what is shown stays while it is read again, and when that fails
	n := f.count()
	f.mu.Lock()
	f.fail = true
	f.mu.Unlock()
	v.Refresh()
	if names() != "B,X,first" {
		t.Errorf("reading it again shows %q", names())
	}
	e.until(t, "another reading", func() bool { return f.count() == n+1 && !v.folders.data.busy() })
	e.frame()
	if names() != "B,X,first" {
		t.Errorf("after one that failed: %q", names())
	}
	v.openInFolder(&v.folders.items[0])
	e.until(t, "the one that fails", func() bool { return f.count() == n+2 && v.folders.taken })
	if r := v.rowsFor(); r[len(r)-1].kind != cfrEmpty || !strings.Contains(r[len(r)-1].empty, "opened") {
		t.Errorf("a folder that doesn't open shows %+v", r[len(r)-1])
	}
}

// The way fits whatever its names are, and its last folder is always there.
func TestFolderWayFits(t *testing.T) {
	var words []string
	theme.DrawHook = func(s string) { words = append(words, s) }
	defer func() { theme.DrawHook = nil }()
	v, h, e, _ := cfView(t, false)
	h.app.Folder = (&folderAsks{}).read
	h.app.TeamOf = func(string) (string, bool, bool) { return "Team", true, true }
	v.setType(cfFolders)
	e.until(t, "the folder", func() bool { return v.folders.taken })
	for i := range 4 {
		v.folders.way = append(v.folders.way, &cfPlace{id: "c", name: strings.Repeat("longa ", 4) + string(rune('1'+i))})
	}
	for _, w := range []int{1100, 700, 420, 300} {
		e.size.X = w
		e.frame()
		words = nil
		e.frame()
		all := strings.Join(words, "|")
		if !strings.Contains(all, "files-gallery") || w > 420 && !strings.Contains(all, "longa 4") {
			t.Errorf("%d wide: %s", w, all)
		}
		if dots := slices.Contains(words, "…"); dots != (w < 1100) {
			t.Errorf("%d wide: … is %v: %s", w, dots, all)
		}
	}
}
