package demo

import (
	"cmp"
	"slices"
	"time"

	"github.com/some-du6e/clack/internal/slack"
)

// ThreadMarks is a Remote whose service keeps how far the viewer read each thread, and
// which ones they follow. Its methods must not block.
type ThreadMarks interface {
	// ThreadRead is told that a thread is read up to ts or, left unread, from after ts on.
	ThreadRead(ch, root, ts string, unread bool)
	ThreadFollow(ch, root string, on bool)
}

// ThreadState is what the service has of a thread.
type ThreadState struct {
	Root   string
	Read   string // the last reply read, "" when it doesn't say
	Left   string // what comes after it was left unread, "" when nothing was
	LeftAt string // tells one time it was left unread from another
	Follow *bool  // what the viewer asked for, nil when they didn't
}

func (w *World) threadMarks() ThreadMarks {
	if w.custom == nil || w.custom.ReadOnly {
		return nil
	}
	m, _ := w.custom.Remote.(ThreadMarks)
	return m
}

// markThreadLocked has what Activity says of a thread, or of a conversation itself, read up
// to ts; left unread, what comes after ts is news again.
func (w *World) markThreadLocked(ch, root, ts string, unread bool) (refs []string) {
	refs = w.readUpToLocked(ch, root, ts)
	if unread { // the mentions in it are news again
		for _, e := range w.activity {
			if e.ch == ch && e.thread == root && e.Type != "message_reaction" && tsBefore(ts, e.ts) {
				e.Unread = true
				delete(w.actDone, e.id)
			}
		}
	}
	return refs
}

// ThreadsSince are the threads answered since then, by conversation, those answered last
// first: all of them, or the ones followed that have something unread.
func (w *World) ThreadsSince(since time.Time, unread bool) map[string][]string {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := map[string][]string{}
	for ch, th := range w.replies {
		for root, rs := range th {
			if len(rs) == 0 || tsMicros(rs[len(rs)-1].TS) < since.UnixMicro() {
				continue
			}
			p := w.msgPtrLocked(ch, root)
			if p == nil || unread && !(w.followsLocked(ch, p) && w.threadUnreadLocked(ch, root)) {
				continue
			}
			out[ch] = append(out[ch], root)
		}
		last := func(root string) int64 { return tsMicros(th[root][len(th[root])-1].TS) }
		slices.SortFunc(out[ch], func(x, y string) int { return cmp.Compare(last(y), last(x)) })
	}
	return out
}

func (w *World) threadUnreadLocked(ch, root string) bool {
	read := w.threadReadLocked(ch, root)
	return slices.ContainsFunc(w.replies[ch][root], func(r slack.Message) bool { return r.User != SelfID && tsBefore(read, r.TS) })
}

// SyncThreads has ch's threads as the service has them: what was read, left unread,
// followed or not any more on another device.
func (w *World) SyncThreads(ch string, all []ThreadState) {
	var evs []any
	var refs []string
	w.mu.Lock()
	for _, t := range all {
		p := w.msgPtrLocked(ch, t.Root)
		if p == nil {
			continue
		}
		key := ch + "/" + t.Root
		s, was := w.subs[key], w.threadReadLocked(ch, t.Root)
		kind := ""
		switch {
		case t.Left != "" && t.LeftAt != s.Left: // what was seen once doesn't come back after it was read here
			s.Read, s.At, s.Left = t.Left, time.Now().UnixMicro(), t.LeftAt
			kind = "thread_marked"
		case t.Left == "" && t.Read != "" && tsBefore(was, t.Read):
			s.Read = t.Read
			kind = "thread_marked"
		}
		followed := w.followsLocked(ch, p)
		if t.Follow != nil {
			s.Follow = t.Follow
		}
		w.subs[key] = s
		if kind != "" {
			refs = append(refs, w.markThreadLocked(ch, t.Root, s.Read, t.Left != "")...)
		}
		if now := w.followsLocked(ch, p); now != followed {
			if kind = "thread_unsubscribed"; now {
				kind = "thread_subscribed"
			}
		}
		if kind != "" {
			evs = append(evs, threadEvent(kind, ch, t.Root, w.threadReadLocked(ch, t.Root)))
		}
	}
	if len(evs) > 0 {
		evs = append(evs, w.threadStateLocked())
	}
	w.mu.Unlock()
	if len(evs) == 0 {
		return
	}
	w.pushAll(evs)
	w.TellBadges()
	w.tellRead(refs)
}
