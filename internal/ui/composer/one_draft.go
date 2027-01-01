package composer

import (
	"slices"
	"sync"
	"weak"

	"github.com/some-du6e/clack/internal/core"
)

// The open fields of a conversation or a thread (the main view's and the split view's, a
// thread's pane and the Threads page) are one draft: what is written in one of them is in
// the others, as it is what the conversation keeps.

// oneDraft is what they share. An edit's field, or a form's, has one of its own.
type oneDraft struct {
	// back is the message that failed and was put back in the field, and had what the
	// field had then (holds)
	back   *outgoing
	had    string
	sought bool     // whether there is one was asked (adoptBack)
	quote  *quoting // the message being answered (quote.go)
	// gen is the key's swap count when the fields took its slot (stash_draft.go): their
	// saves are dropped once another draft has it
	gen uint64

	app    weak.Pointer[core.App]
	fields []weak.Pointer[Composer] // in the order they were opened
}

// openFields are the drafts with a field open, by draftKey. It holds the fields weakly: one
// its view dropped without Close (a session ended, signed out) goes with its App
// (TestFinishedSessionIsCollected).
var openFields struct {
	sync.Mutex
	m map[string]*oneDraft
}

// open are the fields open now, without the ones that went (openFields is locked).
func (o *oneDraft) open() (out []*Composer) {
	o.fields = slices.DeleteFunc(o.fields, func(p weak.Pointer[Composer]) bool {
		c := p.Value()
		if c != nil {
			out = append(out, c)
		}
		return c == nil
	})
	return out
}

// join has c be one of its draft's open fields.
func (c *Composer) join() {
	openFields.Lock()
	defer openFields.Unlock()
	app := weak.Make(c.api.a)
	o := openFields.m[c.key()]
	if o == nil || o.app != app || len(o.open()) == 0 {
		o = &oneDraft{app: app, gen: attachGenOf(c.key())}
		if openFields.m == nil {
			openFields.m = map[string]*oneDraft{}
		}
		openFields.m[c.key()] = o
	}
	o.fields = append(o.fields, weak.Make(c))
	c.one = o
}

// part is join's opposite.
func (c *Composer) part() {
	openFields.Lock()
	defer openFields.Unlock()
	o := c.one
	o.fields = slices.DeleteFunc(o.fields, func(p weak.Pointer[Composer]) bool { return p == weak.Make(c) })
	if len(o.open()) == 0 && openFields.m[c.key()] == o {
		delete(openFields.m, c.key())
	}
}

// fieldsOf are the open fields of a draft, in the order they were opened.
func fieldsOf(key string) []*Composer {
	openFields.Lock()
	defer openFields.Unlock()
	if o := openFields.m[key]; o != nil {
		return o.open()
	}
	return nil
}

// liveComposer is the one opened last, for what finds the draft's field open
// (SelectStashedDraft).
func liveComposer(key string) *Composer {
	if all := fieldsOf(key); len(all) > 0 {
		return all[len(all)-1]
	}
	return nil
}

// forgetLive drops a finished session's fields (ForgetCore), so nothing finds one. Their
// timers are left to run out: ForgetCore runs off the UI goroutine (a sign-out's), which
// owns them, and what one queues after the session's Release is dropped (laterFor); the
// retry's and the hint's hold their composer weakly.
func forgetLive(a *core.App) {
	openFields.Lock()
	defer openFields.Unlock()
	for k, o := range openFields.m {
		if o.app == weak.Make(a) || len(o.open()) == 0 {
			delete(openFields.m, k)
		}
	}
}

// share shows in the draft's other open fields what this one has now.
func (c *Composer) share() {
	if c.noDraft() {
		return
	}
	openFields.Lock()
	all := c.one.open()
	openFields.Unlock()
	has := ""
	for _, o := range all {
		if o == c {
			continue
		}
		if has == "" {
			has = c.holds()
		}
		o.broadcast = c.broadcast
		if o.holds() == has {
			continue
		}
		o.ed.SetDoc(c.ed.Doc().Clone())
		o.lastVer = o.ed.Version()
		o.dsync.synced = o.lastVer // this one saves it
		o.touched = true
		o.h.Invalidate()
	}
}

// keeper is the field to change the draft in: this one, or when it was closed another that
// is open, or else this one again, with what the conversation keeps.
func (c *Composer) keeper() *Composer {
	if !c.closed {
		return c
	}
	if o := liveComposer(c.key()); o != nil && o.api.a == c.api.a {
		return o
	}
	if d := loadDraft(c.ch, c.ts); d == nil {
		c.ed.SetDoc(NewDoc())
	} else if docKey(d) != c.holds() {
		c.ed.SetDoc(d)
	}
	return c
}
