package composer

import (
	"slices"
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
	open []weak.Pointer[Composer]               // in the order they were opened
	left map[weak.Pointer[core.App]][]*leftEdit // the conversation's, and its thread's
	any  atomic.Bool                            // whether left has one, for what asks at each frame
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
	var l *leftEdit
	if i := slices.IndexFunc(edits.left[a], func(l *leftEdit) bool { return l.ch == c.edit.Channel && l.ts == c.edit.TS }); i >= 0 {
		l = edits.left[a][i]
		dropEdit(a, i)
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

// editing is the open field where a's message ts of ch is being changed.
func editing(a *core.App, ch, ts string) *Composer {
	edits.Lock()
	defer edits.Unlock()
	for _, p := range edits.open {
		if c := p.Value(); c != nil && !c.done && !c.closed && c.api.a == a && c.edit.Channel == ch && c.edit.TS == ts {
			return c
		}
	}
	return nil
}

// leaveEdits keeps what a has of the messages being changed, as it goes behind.
func leaveEdits(a *core.App) {
	edits.Lock()
	defer edits.Unlock()
	for _, p := range edits.open {
		c := p.Value()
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
			edits.left = map[weak.Pointer[core.App]][]*leftEdit{}
		}
		edits.left[weak.Make(a)] = append(edits.left[weak.Make(a)], l)
		edits.any.Store(true)
		c.closed = true // the list that has it is gone
	}
}

// editsLeft is whether a workspace that is behind has a message being changed.
func editsLeft() bool {
	if !edits.any.Load() {
		return false
	}
	edits.Lock()
	defer edits.Unlock()
	for p := range edits.left {
		if a := p.Value(); a != nil && !a.Released() {
			return true
		}
	}
	return false
}

// dropEdit takes one of a's out (edits is locked).
func dropEdit(a weak.Pointer[core.App], i int) {
	if edits.left[a] = slices.Delete(edits.left[a], i, i+1); len(edits.left[a]) == 0 {
		delete(edits.left, a)
	}
	edits.any.Store(len(edits.left) > 0)
}

// AnyEditLeft is whether EditLeft may have one: a list asks at each frame.
func AnyEditLeft() bool { return edits.any.Load() }

// EditLeft is the message of conversation ch, or of its thread, that was being changed when
// a's workspace went behind and isn't again yet, "" for none. One that was deleted meanwhile
// is let go of.
func EditLeft(a *core.App, ch, thread string, deleted func(ts string) bool) string {
	if a == nil || !edits.any.Load() {
		return ""
	}
	edits.Lock()
	defer edits.Unlock()
	w := weak.Make(a)
	for i := 0; i < len(edits.left[w]); {
		switch l := edits.left[w][i]; {
		case l.ch != ch || l.thread != thread:
			i++
		case deleted(l.ts):
			dropEdit(w, i)
		default:
			return l.ts
		}
	}
	return ""
}

func forgetEdits(a *core.App) {
	edits.Lock()
	defer edits.Unlock()
	delete(edits.left, weak.Make(a))
	edits.any.Store(len(edits.left) > 0)
}
