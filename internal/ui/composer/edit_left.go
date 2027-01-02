package composer

import (
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"weak"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/ui/popups"
	"github.com/some-du6e/clack/internal/ui/refocus"
)

// A message being changed in its place is its workspace's, as Slack's is (messageEditWindow,
// which is kept): another one that comes in front closes the list it is in, and it is there
// again, as it was, when the message is. So is a change that was refused.

type leftEdit struct {
	ch, ts        string
	thread        string // the thread it is in the list of, "" for the conversation's
	doc           *Doc
	anchor, caret int
	files         *attachments
	seen          []string    // the files the message had when it was opened
	under         *bool       // true while the dialog that says it was refused is there, which has the keyboard
	here          func() bool // whether its window, where it was refused, is the one being laid out; nil for any
}

var edits struct {
	sync.Mutex
	open []weak.Pointer[Composer]               // in the order they were opened
	left map[weak.Pointer[core.App]][]*leftEdit // the conversation's, and its thread's
	any  atomic.Bool                            // whether left has one, for what asks at each frame
	last map[editOf]int                         // how many times each message was saved
	owed map[editOf]owedFiles
}

type editOf struct {
	app    weak.Pointer[core.App]
	ch, ts string
}

// owedFiles are those that a change added to a message, and was refused with once another
// change had been saved: the nth, which opens again with them if it is refused too.
type owedFiles struct {
	n     int
	chips []*attChip
}

func (c *Composer) editOf() editOf { return editOf{weak.Make(c.api.a), c.edit.Channel, c.edit.TS} }

// savesEdit counts this save of c's message, and returns whether it is the last one still.
func (c *Composer) savesEdit() (still func() bool) {
	of := c.editOf()
	edits.Lock()
	defer edits.Unlock()
	if edits.last == nil {
		edits.last = map[editOf]int{}
	}
	edits.last[of]++
	n := edits.last[of]
	return func() bool {
		edits.Lock()
		defer edits.Unlock()
		return edits.last[of] == n
	}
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
	c.editFiles0, c.att.had = l.seen, max(len(l.seen), c.att.Len())
	c.focusReq = l.under == nil || !*l.under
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
		leaveEdit(c, c.ed.Doc().Clone(), nil)
		c.closed = true // the list that has it is gone
	}
}

// leaveEdit keeps doc for c's message (edits is locked).
func leaveEdit(c *Composer, doc *Doc, under *bool) {
	l := &leftEdit{ch: c.edit.Channel, ts: c.edit.TS, doc: doc, files: c.att, seen: c.editFiles0, under: under}
	if w, ok := c.h.(interface{ SameWindow() func() bool }); ok && under != nil {
		l.here = w.SameWindow()
	}
	l.anchor, l.caret = c.ed.Selection()
	if c.EditInThread {
		if l.thread = c.edit.ThreadTS; l.thread == "" {
			l.thread = l.ts
		}
	}
	if edits.left == nil {
		edits.left = map[weak.Pointer[core.App]][]*leftEdit{}
	}
	a := weak.Make(c.api.a)
	edits.left[a] = append(slices.DeleteFunc(edits.left[a], func(o *leftEdit) bool { return o.ch == l.ch && o.ts == l.ts }), l)
	edits.any.Store(true)
}

// newTo are the files among chips that the message didn't have (had).
func newTo(had []string, chips []*attChip) []*attChip {
	return slices.DeleteFunc(slices.Clone(chips), func(c *attChip) bool { return c.prepared != nil && slices.Contains(had, c.prepared.ID) })
}

// owe keeps added, files that weren't saved, for the last change of the message.
func owe(of editOf, added []*attChip) {
	if len(added) == 0 {
		return
	}
	edits.Lock()
	defer edits.Unlock()
	if edits.owed == nil {
		edits.owed = map[editOf]owedFiles{}
	}
	o := edits.owed[of]
	if n := edits.last[of]; o.n != n {
		o = owedFiles{n: n}
	}
	o.chips = append(o.chips, added...)
	edits.owed[of] = o
}

// owed takes what owe kept for the last change, which ended.
func owed(of editOf) []*attChip {
	edits.Lock()
	defer edits.Unlock()
	o := edits.owed[of]
	delete(edits.owed, of)
	if o.n != edits.last[of] {
		return nil
	}
	return o.chips
}

// editRefused is the end of a change that wasn't saved (saveMessageEdit's catch): it is in
// its message's place again as it was written, was and its files, and a dialog says why. One
// whose message is gone has no place. One that was begun meanwhile goes on: it started from
// what this one said, and gets the files that this one was to add. One that was saved again
// since isn't opened over what it says now: still is savesEdit's. On any goroutine.
func (c *Composer) editRefused(was *Doc, chips []*attChip, still func() bool, err error) {
	c.later(func() {
		under := true
		a, ch, ts := c.api.a, c.edit.Channel, c.edit.TS
		last := still()
		var next *Composer
		if a != nil {
			next = editing(a, ch, ts)
		}
		switch {
		case a == nil:
		case !last:
			owe(c.editOf(), newTo(c.editFiles0, chips))
		case next != nil:
			next.att.putAfter(newTo(c.editFiles0, chips))
		case popups.APICode(err) != "message_not_found":
			c.att.putBack(chips)
			c.att.putAfter(owed(c.editOf()))
			edits.Lock()
			leaveEdit(c, was, &under)
			edits.Unlock()
			c.h.Invalidate()
		}
		popups.EditMessageError(c.h, err, func() { // EditMessageErrorDialog
			under = false
			if c := editing(a, ch, ts); c != nil {
				refocus.Cancel() // whatever had it since the edit was saved
				c.Focus()
			}
		})
	})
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
		case l.here != nil && !l.here():
			i++
		default:
			return l.ts
		}
	}
	return ""
}

func forgetEdits(a *core.App) {
	edits.Lock()
	defer edits.Unlock()
	w := weak.Make(a)
	delete(edits.left, w)
	maps.DeleteFunc(edits.last, func(of editOf, _ int) bool { return of.app == w })
	maps.DeleteFunc(edits.owed, func(of editOf, _ owedFiles) bool { return of.app == w })
	edits.any.Store(len(edits.left) > 0)
}
