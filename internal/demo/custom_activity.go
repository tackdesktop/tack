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
	switch {
	case unread && w.activityReadLocked(id, typ, ch, ts, thread):
		unread, refs = false, []string{ref} // the service doesn't know
	case !unread && thread != "" && thread != ts && typ != "message_reaction":
		w.readThereLocked(ch, thread, ts)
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
		e.Unread, e.FeedTS, e.refs, e.Archived = unread, ts, append(e.refs, ref), w.cleared[e.id] != 0
		sort.SliceStable(w.activity, func(i, j int) bool { return tsBefore(w.activity[j].FeedTS, w.activity[i].FeedTS) })
	}
	w.mu.Unlock()
	w.tellRead(refs)
}

// readThereLocked takes that the viewer read a reply at the service: its
// thread is read up to it, unless they marked the thread here since.
func (w *World) readThereLocked(ch, thread, ts string) {
	key := ch + "/" + thread
	if s := w.subs[key]; tsMicros(ts) > s.At && tsBefore(w.threadReadLocked(ch, thread), ts) {
		s.Read = ts
		w.subs[key] = s
	}
}

var mentionTypes = []string{"at_user", "at_channel", "at_user_group", "keyword"}

// mentionItemsLocked counts the unread mentions in the Activity list, of
// channels and of threads: the numbers on its tab and on Threads. Counted
// from the messages they could tell of one the list shows as read.
func (w *World) mentionItemsLocked() (channels, threads int) {
	for _, e := range w.activity {
		if !e.Unread || e.Archived || !slices.Contains(mentionTypes, e.Type) {
			continue
		}
		if e.thread != "" {
			threads++
		} else if c, ok := w.convLocked(e.ch); !ok || !c.IsIM && !c.IsMPIM { // those count as what they are: messages to the viewer
			channels++
		}
	}
	return channels, threads
}

// TellBadges tells the client of the numbers as they are now.
func (w *World) TellBadges() {
	w.mu.Lock()
	evs := []any{w.badgesLocked(), w.threadStateLocked()}
	w.mu.Unlock()
	w.pushAll(evs)
}

func (w *World) badgesLocked() map[string]any {
	channels, mentions := w.mentionItemsLocked()
	threads, _ := w.threadUnreadsLocked()
	rest := -channels - mentions // with every number at 0 the client takes the whole list as read
	for _, e := range w.activity {
		if e.Unread && !e.Archived {
			rest++
		}
	}
	return map[string]any{"type": "badge_counts_updated", "counts": map[string]any{"channels": channels, "thread_mentions": mentions, "thread_unreads": threads, "dms": rest}}
}

func (w *World) activityReadLocked(id, typ, ch, ts, thread string) bool {
	if _, done := w.actDone[id]; done {
		return true
	}
	switch typ {
	case "at_user", "at_channel", "at_user_group", "keyword", "thread_v2":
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
			if refs = append(refs, e.refs...); len(e.refs) == 0 {
				refs = append(refs, "") // read, with nothing to tell the service
			}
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

// clearLocked takes an item out of the Activity's inbox, or puts it back.
func (w *World) clearLocked(e *actEntry, on bool) {
	if e.Archived = on; on {
		w.cleared[e.id] = time.Now().UnixMicro()
	} else {
		delete(w.cleared, e.id)
	}
}

// latest is the part of at kept for the next start.
func latest(at map[string]int64) map[string]int64 {
	ids := make([]string, 0, len(at))
	for id := range at {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(x, y string) int { return cmp.Compare(at[y], at[x]) })
	out := map[string]int64{}
	for _, id := range ids[:min(len(ids), activityKept)] {
		out[id] = at[id]
	}
	return out
}
