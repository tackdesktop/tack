package ui

import (
	"image"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/io/key"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/messages"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// With Teams the viewer's own profile offers nothing to change of who they are,
// which is the company's, and the x of their file takes it out of the message. It
// would delete it in Slack. With TACK_INLINE_SHOTS_DIR they are drawn.
func TestTackOwn(t *testing.T) {
	e, s, _ := tackWindow(t, "pt-BR", image.Pt(1440, 1000), 1)
	dir := os.Getenv("TACK_INLINE_SHOTS_DIR")
	e.a.OpenProfile(image.Point{}, demo.SelfID)
	e.settle(500 * time.Millisecond)
	words := e.drawnFrame()
	if !slices.Contains(words, "Definir um status") {
		t.Fatalf("no profile: %s", strings.Join(words, "|"))
	}
	for _, w := range []string{"Editar", "Adicionar pronomes", "Ver como"} {
		if slices.Contains(words, w) {
			t.Errorf("it offers %q", w)
		}
	}
	if dir != "" {
		e.shotTo(t, dir, "own-profile")
	}

	c := e.a.Core()
	dm := ""
	for _, id := range c.S.ConvIDs() {
		cv, _ := c.Conv(id)
		if u, ok := c.User(cv.User); ok && cv.Kind == "im" && strings.HasPrefix(u.RealName, "Elisa") {
			dm = id
		}
	}
	e.openChannel(dm)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(dm) > 0 })
	const link = "https://contoso.sharepoint.com/a/plano.docx"
	f := slack.File{ID: "FDOC", Name: "plano.docx", Title: "plano.docx", Filetype: "docx", PrettyType: "Word", Mode: "external", IsExternal: true, ExternalType: "onedrive", URLPrivate: link, Permalink: link, User: demo.SelfID}
	ts := s.World.Receive(dm, slack.Message{User: demo.SelfID, Text: "segue", Files: []slack.File{f}})
	var r messages.FileRect
	e.until("the file", 15*time.Second, func() bool {
		rs := rectsOf(e.channelFiles(dm), ts)
		if len(rs) == 1 {
			r = rs[0]
		}
		return len(rs) == 1
	})
	var mu sync.Mutex
	var took []string
	s.World.Before(func(method string, f url.Values) (any, bool) {
		if !strings.HasPrefix(method, "files.delete") && method != "chat.removeFile" {
			return nil, false
		}
		mu.Lock()
		defer mu.Unlock()
		took = append(took, method+" "+f.Get("file"))
		return map[string]any{"ok": true}, true
	})
	e.videoHover(mid(r.R), 200*time.Millisecond)
	e.settle(300 * time.Millisecond)
	e.clickAt(image.Pt(r.R.Max.X, r.R.Min.Y), time.Second)
	e.settle(400 * time.Millisecond)
	if words := e.drawnFrame(); !slices.Contains(words, "Remover") || slices.Contains(words, "Excluir arquivo") {
		t.Fatalf("the question: %s", strings.Join(words[max(0, len(words)-12):], "|"))
	}
	if dir != "" {
		e.shotTo(t, dir, "own-file")
	}
	e.press(key.NameReturn, 0)
	e.until("the file leaves", 5*time.Second, func() bool { return len(rectsOf(e.channelFiles(dm), ts)) == 0 })
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(took, []string{"chat.removeFile FDOC"}) {
		t.Errorf("asked %v", took)
	}
}

// The Files page asks Teams nothing of Slack's canvases, lists and trash, and has
// no gear: all it opens is of their sections.
func TestTackFilesPage(t *testing.T) {
	e, s, _ := tackWindow(t, "pt-BR", image.Pt(1440, 1000), 1)
	var mu sync.Mutex
	var asked []string
	s.World.Before(func(method string, _ url.Values) (any, bool) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, method)
		return nil, false
	})
	e.a.Navigate("files")
	e.settle(time.Second)
	if words := e.drawnFrame(); !slices.Contains(words, "Plano do trimestre.docx") {
		t.Fatalf("no files: %s", strings.Join(words, "|"))
	}
	mu.Lock()
	for _, m := range []string{"files.collections.list", "files.recentlyDeleted", "lists.templates", "stars.list"} {
		if slices.Contains(asked, m) {
			t.Errorf("it asked %s", m)
		}
	}
	mu.Unlock()
	before := len(e.drawnFrame())
	e.clickAt(image.Pt(370, 78), 300*time.Millisecond) // where the gear is in Slack
	e.settle(300 * time.Millisecond)
	if after := e.drawnFrame(); len(after) != before {
		t.Errorf("a menu opened: %s", strings.Join(after[before:], "|"))
	}
}

// The introduction of the viewer's own notes offers their profile to be seen, not changed.
func TestTackOwnNotes(t *testing.T) {
	e, _, _ := tackWindow(t, "pt-BR", image.Pt(1200, 800), 1)
	drawn := func() string {
		var all []string
		theme.DrawHook = func(s string) { all = append(all, s) }
		defer func() { theme.DrawHook = nil }()
		e.settle(300 * time.Millisecond)
		return strings.Join(all, "\n")
	}
	self := e.a.Core().Self().ID
	for _, c := range e.a.Core().RecentSnapshot().Convs {
		if c.User == self {
			e.openChannel(c.ID)
		}
	}
	e.until("the notes' introduction", 10*time.Second, func() bool { return strings.Contains(drawn(), "Ver perfil") })
	if strings.Contains(drawn(), "Editar perfil") {
		t.Error("the viewer's own notes offer to change a profile that is the company's")
	}
}

// A conversation's details close at the first Escape, also opened with the caret in a field.
func TestTackDetailsEscape(t *testing.T) {
	e, _, _ := tackWindow(t, "pt-BR", image.Pt(1200, 800), 1)
	c := e.a.Core()
	for _, cv := range c.RecentSnapshot().Convs {
		if cv.Kind != "channel" {
			continue
		}
		e.openChannel(cv.ID)
		e.clickAt(image.Pt(220, 103), time.Second) // "Encontrar uma conversa…"
		e.typeText("zz")
		e.settle(300 * time.Millisecond)
		e.a.OpenDetails(cv.ID)
		e.settle(300 * time.Millisecond)
		if len(e.a.overlays) != 1 {
			t.Fatalf("%d are open", len(e.a.overlays))
		}
		e.press(key.NameEscape, 0)
		e.settle(300 * time.Millisecond)
		if n := len(e.a.overlays); n != 0 {
			t.Errorf("after Escape %d are open", n)
		}
		return
	}
	t.Fatal("no channel")
}
