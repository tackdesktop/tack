package composer

import (
	"log"
	"sync"
	"time"
	"weak"

	"github.com/some-du6e/clack/internal/core"
)

// What is being written is its session's. One that goes behind another is still connected:
// the last words, which a pause in typing was to save, are saved as it goes, and what Slack
// has is read from there when it is in front again, as it may have been written on since, on
// another device. What Slack doesn't have yet stays here until it does.

// draftsOf is whose each draft is, by draftKey: a conversation shared by two workspaces has
// one id in both.
var draftsOf struct {
	sync.Mutex
	app   map[string]weak.Pointer[core.App]
	leave map[string]bool // its session went behind: goes once it is saved
}

// take has key be a draft of a's, in front.
func take(key string, a *core.App) {
	draftsOf.Lock()
	defer draftsOf.Unlock()
	delete(draftsOf.leave, key)
	if was, ok := draftsOf.app[key]; ok && was != weak.Make(a) {
		dropDraft(key)
	}
	if draftsOf.app == nil {
		draftsOf.app, draftsOf.leave = map[string]weak.Pointer[core.App]{}, map[string]bool{}
	}
	draftsOf.app[key] = weak.Make(a)
}

// dropDraft forgets what is kept of a draft (draftsOf is locked).
func dropDraft(key string) {
	drafts.Lock()
	delete(drafts.m, key)
	drafts.Unlock()
	serverDraftIDs.Delete(key)
	attStore.Lock()
	delete(attStore.m, key)
	attStore.Unlock()
	delete(draftsOf.app, key)
	delete(draftsOf.leave, key)
}

// isOf reports whether key is a's draft still.
func isOf(key string, a *core.App) bool {
	draftsOf.Lock()
	defer draftsOf.Unlock()
	was, ok := draftsOf.app[key]
	return !ok || was == weak.Make(a)
}

// Behind closes the fields of a session that goes behind another, its drafts saved.
func Behind(a *core.App) {
	leaveEdit(a)
	openFields.Lock()
	var all []*Composer
	for _, o := range openFields.m {
		if o.app == weak.Make(a) {
			all = append(all, o.open()...)
		}
	}
	openFields.Unlock()
	for _, c := range all {
		c.Close()
	}
	forgetLater(a)
	draftsOf.Lock()
	var keys []string
	for k, of := range draftsOf.app {
		if of == weak.Make(a) {
			draftsOf.leave[k] = true
			keys = append(keys, k)
		}
	}
	draftsOf.Unlock()
	for _, k := range keys {
		leaves(k)
	}
}

// Quit closes every field and waits, for so long at most, for what they had to be saved: the
// app is closing.
func Quit(most time.Duration) {
	openFields.Lock()
	var all []*Composer
	for _, o := range openFields.m {
		all = append(all, o.open()...)
	}
	openFields.Unlock()
	for _, c := range all {
		c.Close()
	}
	for end := time.Now().Add(most); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		out := false
		draftOps.Range(func(_, v any) bool {
			q := v.(*draftQueue)
			q.mu.Lock()
			out = q.running
			q.mu.Unlock()
			return !out
		})
		if !out {
			return
		}
	}
	log.Print("composer: closing with a draft not saved yet")
}

// leaves forgets key if its session is behind and Slack has all of it.
func leaves(key string) {
	draftsOf.Lock()
	defer draftsOf.Unlock()
	if !draftsOf.leave[key] {
		return
	}
	if saves, dirty := draftKeyBusy(key); saves > 0 || dirty {
		return
	}
	attStore.Lock()
	att := attStore.m[key]
	attStore.Unlock()
	if att == nil || att.Len() == len(att.draftFileIDs()) && !att.picking.Load() && att.dialogs.Load() == 0 { // nothing is to come to it still
		dropDraft(key)
	}
}
