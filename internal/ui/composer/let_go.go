package composer

import (
	"sync"
	"sync/atomic"

	"github.com/some-du6e/clack/internal/core"
)

// The field of a conversation, or of a thread, is its draft that isn't scheduled. Once that
// one is scheduled, sent, deleted or changed in Drafts & sent, or on another device, the field
// lets go of it, as Slack's does: it is empty, and what is written in it next is another
// draft. What was written in it and isn't saved yet stays, as that other draft.

// parted are the drafts fields let go of, and haven't taken again.
var parted struct {
	sync.Mutex
	ids map[string]bool // true while it is being changed: it isn't to be taken yet
	// answers are the messages they answered, for the field that takes one again: a draft
	// doesn't have that
	answers map[string]*quoting
	gen     atomic.Uint64 // changes as one may be taken again
}

func init() { core.DraftLeft = draftLeft }

// LetGo has the fields let go of drafts that are about to be sent, scheduled, deleted or
// changed somewhere else than in them (UI goroutine). back is called once that is done, or was
// refused, on any goroutine: a field that has nothing takes what is its draft then.
func LetGo(h interface{ Core() *core.App }, ids ...string) (back func()) {
	a := h.Core()
	parted.Lock()
	if parted.ids == nil {
		parted.ids = map[string]bool{}
	}
	for _, id := range ids {
		parted.ids[id] = true
	}
	parted.Unlock()
	var keys []string
	for _, id := range ids {
		if key := detach(a, id); key != "" {
			if all := fieldsOf(key); len(all) > 0 && all[0].one.quote != nil {
				parted.Lock()
				if parted.answers == nil {
					parted.answers = map[string]*quoting{}
				}
				parted.answers[id] = all[0].one.quote
				parted.Unlock()
			}
			letGo(a, key)
			keys = append(keys, key)
		}
	}
	return func() {
		parted.Lock()
		for _, id := range ids {
			if parted.ids[id] {
				parted.ids[id] = false
			}
		}
		parted.Unlock()
		parted.gen.Add(1)
		for _, key := range keys {
			for _, c := range fieldsOf(key) {
				c.h.Invalidate()
			}
		}
	}
}

// draftLeft is core.DraftLeft. What the fields themselves send or delete was detached before.
func draftLeft(a *core.App, id string) {
	key := detach(a, id)
	if key == "" {
		return
	}
	all := fieldsOf(key)
	if len(all) == 0 {
		letGo(a, key)
		return
	}
	laterFor(a, all[0].h, func() {
		if attachedDraftID(key) == "" && isOf(key, a) { // no other one was made, or taken, since
			letGo(a, key)
		}
	})
}

// detach has nothing more be saved in draft id of a's, and returns the key of the field whose
// draft it was, "" for none.
func detach(a *core.App, id string) (key string) {
	if id == "" {
		return ""
	}
	serverDraftIDs.Range(func(k, v any) bool {
		if v == id && isOf(k.(string), a) && serverDraftIDs.CompareAndDelete(k, v) {
			key = k.(string)
			parted.Lock()
			if _, ok := parted.ids[id]; !ok {
				if parted.ids == nil {
					parted.ids = map[string]bool{}
				}
				parted.ids[id] = false
			}
			parted.Unlock()
		}
		return key == ""
	})
	return key
}

// attachTo has key's field save in draft id.
func attachTo(key, id string) {
	parted.Lock()
	delete(parted.ids, id)
	parted.Unlock()
	serverDraftIDs.Store(key, id)
}

// answered is what the field that let go of draft id answered, nil for nothing.
func answered(id string) *quoting {
	parted.Lock()
	defer parted.Unlock()
	q := parted.answers[id]
	delete(parted.answers, id)
	return q
}

// letGoOf is whether fields let go of draft id, and haven't taken it again.
func letGoOf(id string) bool {
	parted.Lock()
	defer parted.Unlock()
	_, ok := parted.ids[id]
	return ok
}

// letGo empties key's fields, and what is kept of them, unless something in them isn't saved.
func letGo(a *core.App, key string) {
	attStore.Lock()
	att := attStore.m[key]
	attStore.Unlock()
	if att != nil && att.core != a {
		att = nil
	}
	if saves, dirty := draftKeyBusy(key); saves > 0 || dirty || att != nil && att.toCome() {
		return
	}
	all := fieldsOf(key)
	for _, c := range all {
		if c.ed.Version() != c.dsync.synced || c.attVer != c.dsync.syncedAtt {
			return
		}
	}
	drafts.Lock()
	delete(drafts.m, key)
	drafts.Unlock()
	if att != nil {
		att.replaceFiles(nil)
		att.mu.Lock()
		att.total, att.gifs, att.table = 0, nil, nil
		att.mu.Unlock()
	}
	for _, c := range all {
		c.ed.SetDoc(NewDoc())
		c.lastVer = c.ed.Version()
		c.dsync.synced = c.lastVer
		c.broadcast, c.one.quote = false, nil
		c.touched, c.srvGen = false, 0
		c.clearLiveDraft()
		c.h.Invalidate()
	}
}

// toCome is whether a file of a's hasn't been given to Slack yet, or is being chosen.
func (a *attachments) toCome() bool {
	return a.Len() != len(a.draftFileIDs()) || a.picking.Load() || a.dialogs.Load() > 0
}

// serverDraft is the draft that is c's conversation's, for a field that has nothing.
func (c *Composer) serverDraft() (core.Draft, bool) {
	d, ok := c.api.a.DraftFor(c.ch, c.ts)
	if ok {
		parted.Lock()
		defer parted.Unlock()
		ok = !parted.ids[d.ID]
	}
	return d, ok
}
