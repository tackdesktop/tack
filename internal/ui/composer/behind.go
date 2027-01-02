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
	// left are the ones that went, and aren't back: Slack has them
	left map[leftDraft]bool
}

type leftDraft struct {
	key string
	of  weak.Pointer[core.App]
}

// take has key be a draft of a's, in front.
func take(key string, a *core.App) {
	draftsOf.Lock()
	defer draftsOf.Unlock()
	delete(draftsOf.leave, key)
	delete(draftsOf.left, leftDraft{key, weak.Make(a)})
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

// gone reports whether key is a draft of a's that went with its session, which is in front
// again, and no field has asked Slack for it since.
func gone(key string, a *core.App) bool {
	draftsOf.Lock()
	defer draftsOf.Unlock()
	return draftsOf.left[leftDraft{key, weak.Make(a)}]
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
	leaveEdits(a)
	closeFields(a)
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

// closeFields closes the fields of a's drafts, everybody's for nil.
func closeFields(a *core.App) {
	openFields.Lock()
	var all []*Composer
	for _, o := range openFields.m {
		if a == nil || o.app == weak.Make(a) {
			all = append(all, o.open()...)
		}
	}
	openFields.Unlock()
	for _, c := range all {
		c.Close()
	}
}

// Quit closes the fields of a session that ends, or of every one (nil) as the app closes, and
// waits, for so long at most, for what they had to be saved.
func Quit(a *core.App, most time.Duration) {
	closeFields(a)
	for end := time.Now().Add(most); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		out := false
		draftOps.Range(func(k, v any) bool {
			if a != nil && !isOf(k.(string), a) {
				return true
			}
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
		if draftsOf.left == nil {
			draftsOf.left = map[leftDraft]bool{}
		}
		draftsOf.left[leftDraft{key, draftsOf.app[key]}] = true
		dropDraft(key)
	}
}
