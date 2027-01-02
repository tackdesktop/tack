package composer

import (
	"fmt"
	"image"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/fakeslack"
	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/store"
	"github.com/some-du6e/clack/internal/ui/slackc"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// refusals is a field over a service that isn't Slack, which a test has refuse things.
type refusals struct {
	fs    *fakeslack.Server
	app   *core.App
	h     *slickHost
	ch    string
	frame func(c *Composer)
}

func newRefusals(t *testing.T) *refusals {
	fs, err := fakeslack.Start(fakeslack.Small)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fs.Close() })
	e := &refusals{fs: fs, ch: fs.ChannelIDs()[2]}
	e.app = core.New(slack.New(fs.Creds()), store.New(""))
	e.app.NotSlack = true
	e.app.ServeOffline()
	stubTyping(t)
	e.h = &slickHost{app: e.app, th: theme.New(false)}
	ops := new(op.Ops)
	e.frame = func(c *Composer) {
		ops.Reset()
		gtx := layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Constraints{Max: image.Pt(900, 600)}, Now: time.Now()}
		slackc.Frame(gtx)
		c.Layout(gtx)
	}
	return e
}

// until draws c until done.
func (e *refusals) until(t *testing.T, what string, c *Composer, done func() bool) {
	t.Helper()
	for range 1000 {
		e.frame(c)
		if done() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal(what)
}

// A change of a message with more files than a field takes, which is refused, comes back with
// all of them, and the keyboard goes to the field that is there.
func TestRefusedEditKeepsItsFiles(t *testing.T) {
	e := newRefusals(t)
	var mu sync.Mutex
	var got []url.Values
	e.fs.SetHook(func(method string, f url.Values) (any, bool) {
		if method != "chat.update" {
			return nil, false
		}
		mu.Lock()
		defer mu.Unlock()
		got = append(got, f)
		return map[string]any{"ok": false, "error": "cant_update_message"}, true
	})
	t.Cleanup(func() { e.fs.SetHook(nil) })
	m := core.Message{Channel: e.ch, TS: "1762700000.000300", User: e.app.Self().ID, Text: "test"}
	m.Doc.Blocks = []richtext.Block{{Kind: richtext.Paragraph, Spans: []richtext.Span{{Kind: richtext.Text, Text: "test"}}}}
	var all []string
	for i := range 13 {
		id := "F0MANY" + strconv.Itoa(i)
		all = append(all, id)
		m.Doc.Blocks = append(m.Doc.Blocks, richtext.Block{Kind: richtext.FileBlock, File: &richtext.File{ID: id, Name: id + ".png"}})
	}
	asked := func(n int) url.Values {
		mu.Lock()
		defer mu.Unlock()
		if len(got) < n {
			return nil
		}
		return got[n-1]
	}
	c := NewEdit(e.h, m, func() {})
	e.frame(c)
	c.att.remove(c.att.chips[3])
	e.frame(c)
	c.submit()
	other := New(e.h, e.ch, "") // what is drawn meanwhile
	t.Cleanup(other.Close)
	e.until(t, "it never came back", other, AnyEditLeft)
	// it gained a file since, which the field doesn't show
	m.Doc.Blocks = append(m.Doc.Blocks, richtext.Block{Kind: richtext.FileBlock, File: &richtext.File{ID: "F0LATER", Name: "later.png"}})
	c2 := NewEdit(e.h, m, func() {})
	e.frame(c2)
	if c2.att.Len() != 12 || c2.tooManyFiles() {
		t.Errorf("it came back with %d files of 12, too many %v", c2.att.Len(), c2.tooManyFiles())
	}
	c.focusReq, c2.focusReq = false, false
	c2.att.toField()
	if c.focusReq || !c2.focusReq {
		t.Errorf("from its files the keyboard goes to the field there was %v, to the one there is %v", c.focusReq, c2.focusReq)
	}
	c2.submit()
	e.until(t, "it wasn't saved again", other, func() bool { return asked(2) != nil })
	if a, b := asked(1), asked(2); a.Get("file_ids") != b.Get("file_ids") || strings.Count(b.Get("file_ids"), ",") != 11 {
		t.Errorf("first it was saved with %s, then with %s", a.Get("file_ids"), b.Get("file_ids"))
	} else if b.Get(slack.SeenFiles) != strings.Join(all, ",") {
		t.Errorf("the files it had as it was opened were %s", b.Get(slack.SeenFiles))
	}
	e.until(t, "it never came back again", other, AnyEditLeft)
	forgetEdits(e.app)
}

// With two fields of one conversation, the keyboard goes back to the one that is there.
func TestFilesOfTwoFieldsFocus(t *testing.T) {
	p, a, b := two(t)
	a.att.add("x.txt", []byte("x"))
	b.Close()
	p.turns(2)
	a.focusReq, b.focusReq = false, false
	a.att.toField()
	if !a.focusReq || b.focusReq {
		t.Errorf("the keyboard goes to the open field %v, to the closed one %v", a.focusReq, b.focusReq)
	}
}

// The files of a scheduled message take longer than any other request may.
func TestScheduleTakesItsTime(t *testing.T) {
	e := newRefusals(t)
	e.app.C.HTTP.Timeout = 300 * time.Millisecond // RequestTimeout, a minute
	e.fs.SetHook(func(method string, f url.Values) (any, bool) {
		if method == "drafts.update" && f.Get("date_scheduled") != "" {
			time.Sleep(900 * time.Millisecond)
		}
		return nil, false
	})
	t.Cleanup(func() { e.fs.SetHook(nil) })
	c := New(e.h, e.ch, "")
	t.Cleanup(c.Close)
	e.frame(c)
	c.ed.InsertText("bom dia")
	c.att.add("video.mp4", []byte("xxxx"))
	e.until(t, "the file never went", c, func() bool {
		c.att.mu.Lock()
		defer c.att.mu.Unlock()
		return len(c.att.chips) == 1 && c.att.chips[0].prepared != nil
	})
	c.schedule(time.Now().Add(time.Hour))
	e.until(t, "it was never scheduled", c, func() bool {
		for _, d := range e.fs.LiveDrafts() {
			if d.DateScheduled > 0 {
				return true
			}
		}
		return false
	})
	for range 50 {
		e.frame(c)
		time.Sleep(10 * time.Millisecond)
	}
	if c.att.Len() != 0 || wrote(c) != "" {
		t.Errorf("it is scheduled, and the field has %q and %d files again", wrote(c), c.att.Len())
	}
}

// What isn't scheduled is back in the field, or in Drafts when the next message is there by
// now: whole in either.
func TestScheduleRefused(t *testing.T) {
	setUp := func(t *testing.T, refused ...string) (*refusals, *Composer) {
		e := newRefusals(t)
		e.fs.SetHook(func(method string, f url.Values) (any, bool) {
			for _, r := range refused {
				if m, arg, _ := strings.Cut(r, "+"); method == m && (arg == "" || f.Get(arg) != "") {
					return map[string]any{"ok": false, "error": "restricted_action"}, true
				}
			}
			return nil, false
		})
		t.Cleanup(func() { e.fs.SetHook(nil) })
		c := New(e.h, e.ch, "")
		t.Cleanup(c.Close)
		e.frame(c)
		c.Quote(core.Message{TS: "1700000000.000100", Username: "Ana", Text: "what"})
		c.ed.InsertText("para as nove")
		c.att.add("contrato.txt", []byte("x"))
		e.until(t, "the file never went", c, func() bool {
			c.att.mu.Lock()
			defer c.att.mu.Unlock()
			return len(c.att.chips) == 1 && c.att.chips[0].prepared != nil
		})
		return e, c
	}
	later := func() time.Time { return time.Now().Add(time.Hour) }
	waiting := func(e *refusals, c *Composer) (out []fakeslack.Draft) { // the drafts but the field's own
		for _, d := range e.fs.LiveDrafts() {
			if strings.Contains(string(d.Blocks), "para as nove") {
				out = append(out, d)
			}
		}
		return out
	}

	e, c := setUp(t, "drafts.update+date_scheduled")
	c.schedule(later())
	e.until(t, "it never came back", c, func() bool { return wrote(c) == "para as nove" && c.att.Len() == 1 && c.att.answer() != nil })
	e.until(t, "the draft that the try left is still there", c, func() bool { return e.fs.CallCount("drafts.delete") > 0 && len(waiting(e, c)) <= 1 })

	e, c = setUp(t, "drafts.update+date_scheduled")
	c.schedule(later())
	c.ed.InsertText("outro assunto")
	e.until(t, "it isn't in Drafts", c, func() bool {
		ds := waiting(e, c)
		return len(ds) == 1 && len(ds[0].FileIDs) == 1 && ds[0].DateScheduled == 0
	})
	for range 30 {
		e.frame(c)
		time.Sleep(10 * time.Millisecond)
	}
	if wrote(c) != "outro assunto" || c.att.Len() != 0 || c.att.answer() != nil {
		t.Errorf("the next message is %q with %d files, answering %v", wrote(c), c.att.Len(), c.att.answer() != nil)
	}

	e, c = setUp(t, "drafts.create")
	c.schedule(later())
	c.ed.InsertText("outro assunto")
	e.until(t, "it is nowhere", c, func() bool {
		return wrote(c) == "para as nove\noutro assunto" && c.att.Len() == 1 && c.att.answer() != nil
	})
}

// A change that is refused once the message was changed again isn't opened over what it says.
func TestRefusedEditOfBefore(t *testing.T) {
	e := newRefusals(t)
	late, refused := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	n := 0
	e.fs.SetHook(func(method string, f url.Values) (any, bool) {
		if method != "chat.update" {
			return nil, false
		}
		mu.Lock()
		n++
		first := n == 1
		mu.Unlock()
		if first {
			<-late
			defer close(refused)
			return map[string]any{"ok": false, "error": "cant_update_message"}, true
		}
		return map[string]any{"ok": true, "channel": e.ch, "ts": "1762700000.000300", "text": "segunda"}, true
	})
	t.Cleanup(func() { e.fs.SetHook(nil) })
	saves := func(k int) func() bool { return func() bool { mu.Lock(); defer mu.Unlock(); return n >= k } }
	m := core.Message{Channel: e.ch, TS: "1762700000.000300", User: e.app.Self().ID, Text: "original"}
	m.Doc.Blocks = []richtext.Block{{Kind: richtext.Paragraph, Spans: []richtext.Span{{Kind: richtext.Text, Text: "original"}}},
		{Kind: richtext.FileBlock, File: &richtext.File{ID: "F0A", Name: "a.png"}}, {Kind: richtext.FileBlock, File: &richtext.File{ID: "F0B", Name: "b.png"}}}
	other := New(e.h, e.ch, "")
	t.Cleanup(other.Close)
	c := NewEdit(e.h, m, func() {})
	e.frame(c)
	c.ed.InsertText("primeira ")
	c.att.remove(c.att.chips[0])
	e.frame(c)
	c.submit()
	e.until(t, "the first was never saved", other, saves(1))
	again := NewEdit(e.h, m, func() {})
	e.frame(again)
	again.ed.InsertText("segunda ")
	again.submit()
	e.until(t, "nor the second", other, saves(2))
	close(late)
	<-refused
	for range 30 {
		if e.frame(other); AnyEditLeft() {
			t.Fatal("the first is open again")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A file is added to a message, whose text is changed again meanwhile. The first is refused, and
// then the second: it is open again with the file too. When the second is taken the file isn't
// kept for a later one.
func TestRefusedEditsKeepTheFile(t *testing.T) {
	for _, taken := range []bool{false, true} {
		t.Run(fmt.Sprintf("the second is taken %v", taken), func(t *testing.T) {
			e := newRefusals(t)
			gates := []chan struct{}{make(chan struct{}), make(chan struct{}), make(chan struct{})}
			var mu sync.Mutex
			began, ended := 0, 0
			e.fs.SetHook(func(method string, f url.Values) (any, bool) {
				if method != "chat.update" {
					return nil, false
				}
				mu.Lock()
				i := began
				began++
				mu.Unlock()
				<-gates[i]
				defer func() { mu.Lock(); ended++; mu.Unlock() }()
				if i == 1 && taken {
					return map[string]any{"ok": true, "channel": e.ch, "ts": "1762700000.000300", "text": "segunda"}, true
				}
				return map[string]any{"ok": false, "error": "cant_update_message"}, true
			})
			t.Cleanup(func() { e.fs.SetHook(nil) })
			is := func(n *int, k int) func() bool { return func() bool { mu.Lock(); defer mu.Unlock(); return *n >= k } }
			m := core.Message{Channel: e.ch, TS: "1762700000.000300", User: e.app.Self().ID, Text: "original"}
			m.Doc.Blocks = []richtext.Block{{Kind: richtext.Paragraph, Spans: []richtext.Span{{Kind: richtext.Text, Text: "original"}}}, {Kind: richtext.FileBlock, File: &richtext.File{ID: "F0A", Name: "a.png"}}}
			other := New(e.h, e.ch, "")
			t.Cleanup(other.Close)
			t.Cleanup(func() { forgetEdits(e.app) })
			change := func(text string, file bool, n int) {
				t.Helper()
				c := NewEdit(e.h, m, func() {})
				e.frame(c)
				c.ed.InsertText(text)
				if file {
					c.att.add("contrato.txt", []byte("x"))
					e.until(t, "the file never went", c, func() bool {
						c.att.mu.Lock()
						defer c.att.mu.Unlock()
						return len(c.att.chips) == 2 && c.att.chips[1].prepared != nil
					})
				}
				c.submit()
				e.until(t, "it was never saved", other, is(&began, n))
			}
			change("primeira ", true, 1)
			change("segunda ", false, 2)
			close(gates[0])
			e.until(t, "the first never ended", other, is(&ended, 1))
			e.turn(other, 100*time.Millisecond)
			if AnyEditLeft() {
				t.Fatal("the first is open again, over the second")
			}
			close(gates[1])
			files := 2
			if taken {
				e.until(t, "the second never ended", other, is(&ended, 2))
				e.turn(other, 100*time.Millisecond)
				change("terceira ", false, 3)
				close(gates[2])
				files = 1
			}
			e.until(t, "it never opened again", other, AnyEditLeft)
			c := NewEdit(e.h, m, func() {})
			e.frame(c)
			if got := c.att.Len(); got != files {
				t.Errorf("it has %d files, and not %d, with %q", got, files, wrote(c))
			}
			c.finishEdit()
		})
	}
}
