package demo

import (
	"cmp"
	"slices"
	"sort"
	"strings"
	"time"
)

// Activity in a custom workspace: what was read stays read at the next start,
// and the service hears of it.

const activityKept = 1000 // of what was read, the latest

func activityID(typ, ch, ts, reaction string) string {
	return strings.Join([]string{typ, ch, ts, reaction}, "|")
}

// AddActivity puts an item of the service's own feed in the viewer's
// Activity, without a notification. ref is its name there, given to
// OnActivityRead once it is read. One about a message the viewer read already
// is read.
func (w *World) AddActivity(typ, ch, ts, thread, actor, reaction, ref string, unread bool) {
	id := activityID(typ, ch, ts, reaction)
	var refs []string
	w.mu.Lock()
	if unread && w.activityReadLocked(id, typ, ch, ts, thread) {
		unread, refs = false, []string{ref} // the service doesn't know
	}
	bundle := ""
	if typ == "thread_v2" {
		bundle = ch + "/" + thread
	}
	known := false
	for _, e := range w.activity {
		same := e.id == id
		if !same && (bundle == "" || e.bundle != bundle || tsBefore(e.FeedTS, ts)) {
			continue
		}
		// it is here, or a newer answer of its thread stands for it
		known = true
		if e.refs = append(e.refs, ref); same && !unread {
			e.Unread = false
		}
		break
	}
	if !known {
		w.addActivityLocked(typ, ch, ts, thread, actor, reaction)
		e := w.activity[0]
		e.Unread, e.FeedTS, e.refs = unread, ts, append(e.refs, ref)
		sort.SliceStable(w.activity, func(i, j int) bool { return tsBefore(w.activity[j].FeedTS, w.activity[i].FeedTS) })
	}
	w.mu.Unlock()
	w.tellRead(refs)
}

func (w *World) activityReadLocked(id, typ, ch, ts, thread string) bool {
	if _, done := w.actDone[id]; done {
		return true
	}
	switch typ {
	case "at_user", "at_channel", "at_user_group", "thread_v2":
		if thread == "" || thread == ts {
			return !tsBefore(w.lastRead[ch], ts)
		}
		return !tsBefore(w.threadReadLocked(ch, thread), ts)
	}
	return false
}

// readActivityLocked marks the items that match read, and returns their names
// at the service.
func (w *World) readActivityLocked(match func(*actEntry) bool) (refs []string) {
	for _, e := range w.activity {
		if !e.Unread || !match(e) {
			continue
		}
		e.Unread = false
		if w.custom != nil {
			w.actDone[e.id] = time.Now().UnixMicro()
			refs = append(refs, e.refs...)
		}
	}
	return refs
}

// readUpToLocked is readActivityLocked for a conversation, or a thread of it,
// read up to ts.
func (w *World) readUpToLocked(ch, thread, ts string) []string {
	return w.readActivityLocked(func(e *actEntry) bool {
		return e.ch == ch && e.thread == thread && e.Type != "message_reaction" && !tsBefore(ts, e.ts)
	})
}

func (w *World) tellRead(refs []string) {
	refs = slices.DeleteFunc(refs, func(r string) bool { return r == "" })
	if len(refs) > 0 && w.custom != nil && w.custom.OnActivityRead != nil {
		go w.custom.OnActivityRead(refs)
	}
}

func (w *World) keptActivityLocked() map[string]int64 {
	ids := make([]string, 0, len(w.actDone))
	for id := range w.actDone {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(x, y string) int { return cmp.Compare(w.actDone[y], w.actDone[x]) })
	out := map[string]int64{}
	for _, id := range ids[:min(len(ids), activityKept)] {
		out[id] = w.actDone[id]
	}
	return out
}
