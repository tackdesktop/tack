package composer

import (
	"sync"
	"sync/atomic"
	"weak"

	"github.com/some-du6e/clack/internal/core"
)

// A message being changed in its place is its workspace's, as Slack's is (messageEditWindow,
// which is kept): another one that comes in front closes the list it is in, and it is there
// again, as it was, when the message is.

type leftEdit struct {
	ch, ts        string
	thread        string // the thread it is in the list of, "" for the conversation's
	doc           *Doc
	anchor, caret int
	files         *attachments
}

var edits struct {
	sync.Mutex
	open []weak.Pointer[Composer] // in the order they were opened
	left map[weak.Pointer[core.App]]*leftEdit
	any  atomic.Bool // whether left has one, for what asks at each frame
}

// goesOn is NewEdit's: c has what was left of changing its message, if it was.
func (c *Composer) goesOn() {
	edits.Lock()
	open := edits.open[:0]
	for _, p := range edits.open {
		if o := p.Value(); o != nil && !o.done && !o.closed {
			open = append(open, p)
		}
	}
	edits.open = append(open, weak.Make(c))
	a := weak.Make(c.api.a)
	l := edits.left[a]
	if l != nil && (l.ch != c.edit.Channel || l.ts != c.edit.TS) {
		l = nil
	}
	if l != nil {
		delete(edits.left, a)
		edits.any.Store(len(edits.left) > 0)
	}
	edits.Unlock()
	if l == nil {
		return
	}
	c.ed.SetDoc(l.doc)
	c.ed.SetSelection(l.anchor, l.caret)
	c.lastVer = c.ed.Version()
	c.att, c.wAtt = l.files, l.files.Layout
}

// leaveEdit keeps what a has of a message being changed, as it goes behind. It is the one
// opened last: a window has one.
func leaveEdit(a *core.App) {
	edits.Lock()
	defer edits.Unlock()
	for i := len(edits.open) - 1; i >= 0; i-- {
		c := edits.open[i].Value()
		if c == nil || c.done || c.closed || c.api.a != a {
			continue
		}
		l := &leftEdit{ch: c.edit.Channel, ts: c.edit.TS, doc: c.ed.Doc().Clone(), files: c.att}
		l.anchor, l.caret = c.ed.Selection()
		if c.EditInThread {
			if l.thread = c.edit.ThreadTS; l.thread == "" {
				l.thread = l.ts
			}
		}
		if edits.left == nil {
			edits.left = map[weak.Pointer[core.App]]*leftEdit{}
		}
		edits.left[weak.Make(a)] = l
		edits.any.Store(true)
		c.closed = true // the list that has it is gone
		return
	}
}

// EditLeft is the message of conversation ch, or of its thread, that was being changed when
// a's workspace went behind and isn't again yet, "" for none.
func EditLeft(a *core.App, ch, thread string) string {
	if a == nil || !edits.any.Load() {
		return ""
	}
	edits.Lock()
	defer edits.Unlock()
	if l := edits.left[weak.Make(a)]; l != nil && l.ch == ch && l.thread == thread {
		return l.ts
	}
	return ""
}

func forgetEdits(a *core.App) {
	edits.Lock()
	defer edits.Unlock()
	delete(edits.left, weak.Make(a))
	edits.any.Store(len(edits.left) > 0)
}
