package views

import (
	"context"
	"errors"
	"fmt"
	"image"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/layout"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/fakeslack"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/slackc"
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
		e := core.FolderEntry{ID: id, Folder: inside >= 0, Inside: inside, Below: q.Words != "", File: slack.File{ID: "F" + id, Name: name, Title: name, Filetype: "docx",
			User: fakeslack.SelfID, Mode: "external", IsExternal: true, ExternalType: "onedrive", URLPrivate: "https://x.example/" + id, Permalink: "https://x.example/" + id,
			Created: time.Now().Unix()}}
		if e.Folder {
			e.File.Filetype = "folder"
		}
		out = append(out, e)
	}
	switch {
	case q.Words != "":
		add("b", "found in B", 2)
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
	shows("B,X,first,last", "files-gallery") // as much as there was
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
	v.openInFolder(&v.folders.items[0]) // it isn't known what is between
	shows("C,<b> & co.docx", "files-gallery/B/…/found in B")
	e.frame()
	v.folders.way[2].crumb.Click()
	e.frame()
	shows("C,<b> & co.docx", "files-gallery/B/…/found in B")
	v.folders.way[1].crumb.Click()
	e.frame()
	shows("C,<b> & co.docx", "files-gallery/B")
	v.runSearch("found")
	shows("found in B", "files-gallery/B")
	v.folders.way[0].crumb.Click()
	shows("B,X,first,last", "files-gallery")
	if v.query != "" || v.search.text() != "" || v.links.sort != core.ChannelFilesNewest {
		t.Errorf("the words stayed: %q %q, sort %q", v.query, v.search.text(), v.links.sort)
	}

	// what is shown stays while it is read again, and when that fails
	fail := func(on bool) { f.mu.Lock(); f.fail = on; f.mu.Unlock() }
	n := f.count()
	fail(true)
	v.Refresh()
	if names() != "B,X,first,last" {
		t.Errorf("reading it again shows %q", names())
	}
	e.until(t, "another reading", func() bool { return f.count() == n+1 && !v.folders.data.busy() })
	e.frame()
	if names() != "B,X,first,last" {
		t.Errorf("after one that failed: %q", names())
	}
	fail(false)
	v.Refresh()
	e.until(t, "both pages again", func() bool { return f.count() == n+3 && !v.folders.data.busy() })
	shows("B,X,first,last", "files-gallery")

	// one that doesn't open says so, and can be tried again there
	fail(true)
	v.openInFolder(&v.folders.items[0])
	e.until(t, "the one that fails", func() bool { return f.count() == n+4 && v.folders.taken })
	if r := v.rowsFor(); r[len(r)-1].kind != cfrFailed || !strings.Contains(r[len(r)-1].title, "opened") {
		t.Errorf("a folder that doesn't open shows %+v", r[len(r)-1])
	}
	e.frame()
	fail(false)
	v.retry.Click()
	shows("C,<b> & co.docx", "files-gallery/B")

	// so does a page that doesn't come
	v.folders.way[0].at, v.folders.way[0].had = layout.Position{}, 0
	v.folders.way[0].crumb.Click()
	shows("B,X,first", "files-gallery")
	fail(true)
	v.loadMore.Click()
	e.until(t, "the page that fails", func() bool { return v.failed(cfFolders) })
	shows("B,X,first", "files-gallery")
	var words []string
	theme.DrawHook = func(s string) { words = append(words, s) }
	v.list.Position = layout.Position{First: 1000}
	e.frame()
	theme.DrawHook = nil
	if all := strings.Join(words, "|"); !strings.Contains(all, "Something went wrong|Try again") || strings.Contains(all, "Load More") {
		t.Errorf("under what there is: %s", all)
	}
	fail(false)
	v.loadMore.Click()
	shows("B,X,first,last", "files-gallery")
}

// What wasn't read doesn't look as if there was nothing, in any of the lists.
func TestChannelFilesFailed(t *testing.T) {
	v, _, e, fs := cfView(t, false)
	idle := func() bool { return !v.media.loading() && !v.files.loading() && !v.links.loading() }
	kind := func() int { r := v.rowsFor(); return r[len(r)-1].kind }
	e.frame()
	e.until(t, "what the channel has", func() bool {
		return idle() && len(v.files.items) > 0 && len(v.links.links) > 0 && len(v.media.items) > 0
	})
	asked := []string{"search.modules.files", "conversations.searchLinks"}
	for _, m := range asked {
		fs.SetFault(m, fakeslack.Fault{Error: "internal_error"})
	}
	v.runSearch("nothing has these words")
	e.until(t, "the lists that fail", idle)
	e.frame()
	for _, typ := range []string{cfAll, cfMedia, cfFiles, cfLinks} {
		v.setType(typ)
		e.until(t, typ, idle)
		if r := v.rowsFor(); len(r) != 2 || kind() != cfrFailed {
			t.Errorf("%s that failed: %v", typ, cfKinds(v.rowsFor()))
		}
	}
	e.frame()
	for _, m := range asked {
		fs.SetFault(m, fakeslack.Fault{})
	}
	v.retry.Click()
	e.frame()
	e.until(t, "another try", func() bool { return idle() && kind() != cfrFailed })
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
	// one that isn't known among the hidden ones: "…" still goes to the one before it
	v.folders.way[3] = &cfPlace{name: "…", gap: true}
	e.size.X = 300
	e.frame()
	e.frame()
	at, ok := image.Point{}, false
	for y := cfListY; y < cfListY+80 && !ok; y += 4 {
		for x := 0; x < e.size.X && !ok; x += 4 {
			e.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(float32(x), float32(y))})
			e.frame()
			at, ok = image.Pt(x, y), v.folders.way[2].crumb.Hovered()
		}
	}
	if !ok {
		t.Fatal("the hidden folders can't be gone to")
	}
	e.click(at)
	if n := len(v.folders.way); n != 3 {
		t.Errorf("… goes to the folder %d", n)
	}
	e.until(t, "that folder", func() bool { return v.folders.taken })
	for i := 3; i < 5; i++ {
		v.folders.way = append(v.folders.way, &cfPlace{id: "c", name: strings.Repeat("longa ", 4) + string(rune('0'+i))})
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

// A window with nothing to draw for a while is still on the tab: what took long to come is
// shown, and nobody asks for it all again. Going to another tab and back does.
func TestChannelFilesIdle(t *testing.T) {
	v, h, e, _ := cfView(t, false)
	var asks atomic.Int32
	slow := make(chan time.Duration, 1)
	slow <- 0
	h.app.Folder = func(_ context.Context, q core.FolderAsk) (out []core.FolderEntry, next, web string, err error) {
		asks.Add(1)
		d := <-slow
		slow <- d
		time.Sleep(d)
		page := 0
		_, _ = fmt.Sscan(q.Next, &page)
		for i := range 3 {
			id := fmt.Sprintf("%s%d-%d", q.ID, page, i)
			out = append(out, core.FolderEntry{ID: id, Folder: true, File: slack.File{ID: "F" + id, Name: id, Title: id}})
		}
		if page < 2 {
			next = fmt.Sprint(page + 1)
		}
		return out, next, "", nil
	}
	h.app.TeamOf = func(string) (string, bool, bool) { return "Team", true, true }
	draw := e.draw
	e.draw = func(gtx layout.Context) { slackc.Frame(gtx); draw(gtx) } // as the window does
	// only what came draws
	answer := func() {
		for v.folders.data.busy() {
			time.Sleep(5 * time.Millisecond)
		}
		e.frame()
	}
	v.setType(cfFolders)
	e.frame()
	answer()
	<-slow
	slow <- 2100 * time.Millisecond
	v.loadMore.Click()
	e.frame()
	answer()
	if n := len(v.folders.items); n != 6 || asks.Load() != 2 {
		t.Errorf("a slow page: %d rows after %d requests", n, asks.Load())
	}
	v.openInFolder(&v.folders.items[0])
	e.frame()
	answer()
	if n := len(v.folders.items); n != 3 || asks.Load() != 3 {
		t.Errorf("a slow folder: %d rows after %d requests", n, asks.Load())
	}

	<-slow
	slow <- 0
	e.draw = func(gtx layout.Context) { slackc.Frame(gtx) } // another tab
	for range 3 {
		e.frame()
	}
	time.Sleep(2100 * time.Millisecond)
	e.draw = func(gtx layout.Context) { slackc.Frame(gtx); draw(gtx) }
	e.frame()
	answer()
	if asks.Load() != 4 {
		t.Errorf("back on the tab: %d requests", asks.Load())
	}
}

// A folder that goes on saying there is more, with nothing in it, doesn't keep the tab
// asking.
func TestFolderEmptyPages(t *testing.T) {
	v, h, e, _ := cfView(t, false)
	var asks atomic.Int32
	h.app.Folder = func(_ context.Context, q core.FolderAsk) (out []core.FolderEntry, next, web string, err error) {
		asks.Add(1)
		if q.Next == "" {
			out = []core.FolderEntry{{ID: "a", File: slack.File{ID: "Fa", Name: "a"}}}
		}
		return out, "more", "", nil
	}
	h.app.TeamOf = func(string) (string, bool, bool) { return "Team", true, true }
	v.setType(cfFolders)
	e.until(t, "the folder", func() bool { return v.folders.taken })
	v.folders.items = append(v.folders.items, make([]fileItem, 500)...)
	was := asks.Load()
	v.Refresh()
	e.until(t, "it again", func() bool { return v.folders.taken && !v.folders.data.busy() })
	if n := asks.Load() - was; n != cfPagesAgain {
		t.Errorf("%d requests", n)
	}
}

// A message that brings a file, or a link, has the lists read again in their place, and the
// tab's peek reads them once.
func TestChannelFilesFollow(t *testing.T) {
	was := freshEvery
	freshEvery = 0
	t.Cleanup(func() { freshEvery = was })
	v, h, e, fs := cfView(t, false)
	var asks atomic.Int32
	fs.SetHook(func(m string, _ url.Values) (any, bool) {
		if m == "search.modules.files" || m == "conversations.searchLinks" {
			asks.Add(1)
		}
		return nil, false
	})
	settled := func() {
		for v.media.data.busy() || v.files.data.busy() || v.links.data.busy() {
			time.Sleep(5 * time.Millisecond)
		}
		e.frame()
	}
	settled()
	e.frame()
	if asks.Load() != 0 {
		t.Fatalf("with nothing new: %d requests", asks.Load())
	}
	rows := len(v.files.items)
	v.Stale()
	v.Stale()
	e.frame()
	if len(v.files.items) != rows {
		t.Errorf("while it is read: %d rows, they were %d", len(v.files.items), rows)
	}
	settled()
	settled()
	first := asks.Load()
	if first != 3 || v.stale.Load() {
		t.Errorf("after a message: %d requests", first)
	}
	v.files.page = 2 // somebody went on reading
	v.Stale()
	e.frame()
	settled()
	if got := asks.Load() - first; got != 2 {
		t.Errorf("with one past its first page: %d requests", got)
	}

	// one after another: what came meanwhile is read once, in its time
	v.files.page = 1
	freshEvery = 300 * time.Millisecond
	v.Refresh()
	settled()
	asks.Store(0)
	for end := time.Now().Add(200 * time.Millisecond); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		v.Stale()
		e.frame()
	}
	if got := asks.Load(); got != 0 {
		t.Errorf("with many messages at once: %d requests already", got)
	}
	time.Sleep(150 * time.Millisecond)
	e.frame()
	settled()
	if got := asks.Load(); got != 3 || v.stale.Load() {
		t.Errorf("with many messages at once: %d requests", got)
	}
	// and opening the tab again has it
	freshEvery = 0
	asks.Store(0)
	v.Stale()
	v.started = false
	e.frame()
	settled()
	settled()
	if got := asks.Load(); got != 3 {
		t.Errorf("opened again after a message: %d requests", got)
	}

	p := NewChannelFiles(h, v.ch)
	p.preview = true
	asks.Store(0)
	e.draw = func(gtx layout.Context) { slackc.Frame(gtx); p.PeekHeight(gtx); p.Layout(gtx) }
	e.frame()
	for p.media.data.busy() || p.files.data.busy() || p.links.data.busy() {
		time.Sleep(5 * time.Millisecond)
	}
	e.frame()
	e.frame()
	if asks.Load() != first {
		t.Errorf("the peek: %d requests, the tab has %d", asks.Load(), first)
	}
}
