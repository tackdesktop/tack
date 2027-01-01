package demo

import (
	"cmp"
	"net/url"
	"slices"
	"time"

	"github.com/some-du6e/clack/internal/slack"
)

// The viewer's threads in a custom workspace, kept here by Slack's rules: a
// thread is followed once they start it, answer in it or are mentioned in it,
// until they say otherwise. What a service keeps of them comes and goes by
// custom_thread_marks.go.

type threadSub struct {
	Read   string `json:"read,omitempty"`   // the last reply read
	At     int64  `json:"at,omitempty"`     // when it was marked, in microseconds
	Follow *bool  `json:"follow,omitempty"` // what the viewer asked for; nil: the rules
	Left   string `json:"left,omitempty"`   // ThreadState.LeftAt, of the last one seen
}

const threadsKept = 1000 // of the marks, the latest

func (w *World) followsLocked(ch string, root *slack.Message) bool {
	if w.custom == nil {
		return w.inThreadLocked(ch, root)
	}
	if s, ok := w.subs[ch+"/"+root.TS]; ok && s.Follow != nil {
		return *s.Follow
	}
	if w.inThreadLocked(ch, root) || hasStr(mentionIDs(root.Text), SelfID) {
		return true
	}
	return slices.ContainsFunc(w.replies[ch][root.TS], func(r slack.Message) bool { return hasStr(mentionIDs(r.Text), SelfID) })
}

// threadReadLocked is the last reply of a thread the viewer read. Answering
// reads what came before.
func (w *World) threadReadLocked(ch, root string) string {
	if w.custom == nil {
		return orStr(w.threadRd[ch+"/"+root], w.seedRead[ch])
	}
	s, marked := w.subs[ch+"/"+root]
	read := s.Read
	if !marked || read == "" {
		read = w.seedRead[ch]
	}
	for _, r := range w.replies[ch][root] {
		if r.User == SelfID && tsMicros(r.TS) > s.At && tsBefore(read, r.TS) {
			read = r.TS
		}
	}
	return read
}

// followedLocked puts the thread's subscription on a copy of its root, as
// Slack sends it: without it the client never marks the thread read.
func (w *World) followedLocked(ch string, m *slack.Message) {
	if w.custom == nil || m.ReplyCount == 0 || m.ThreadTS != "" && m.ThreadTS != m.TS {
		return
	}
	if m.Subscribed = w.followsLocked(ch, m); m.Subscribed {
		m.LastRead = w.threadReadLocked(ch, m.TS)
	}
}

func (w *World) threadMarkCustom(f url.Values) any {
	ch, root, ts := f.Get("channel"), f.Get("thread_ts"), f.Get("ts")
	key := ch + "/" + root
	w.mu.Lock()
	if ts == "" {
		if rs := w.replies[ch][root]; len(rs) > 0 {
			ts = rs[len(rs)-1].TS
		}
	}
	if f.Get("read") == "0" { // from this reply on it is unread
		ts = microTS(tsMicros(ts) - 1)
	}
	s := w.subs[key]
	s.Read, s.At = ts, time.Now().UnixMicro()
	w.subs[key] = s
	refs := w.markThreadLocked(ch, root, ts, f.Get("read") == "0")
	state := w.threadStateLocked()
	w.mu.Unlock()
	if m := w.threadMarks(); m != nil {
		m.ThreadRead(ch, root, ts, f.Get("read") == "0")
	}
	w.pushAll([]any{threadEvent("thread_marked", ch, root, ts), state})
	w.TellBadges()
	w.tellRead(refs)
	return okMap()
}

// threadFollow is subscriptions.thread.add and remove.
func (w *World) threadFollow(f url.Values, on bool) any {
	ch, root := f.Get("channel"), f.Get("thread_ts")
	w.mu.Lock()
	if w.msgPtrLocked(ch, root) == nil {
		w.mu.Unlock()
		return failMap("thread_not_found")
	}
	key := ch + "/" + root
	s := w.subs[key]
	s.Follow = &on
	if s.At == 0 {
		s.At = time.Now().UnixMicro()
	}
	if on && s.Read == "" { // following doesn't bring its past as news
		s.Read = root
		if rs := w.replies[ch][root]; len(rs) > 0 {
			s.Read = rs[len(rs)-1].TS
		}
	}
	w.subs[key] = s
	read, state := w.threadReadLocked(ch, root), w.threadStateLocked()
	w.mu.Unlock()
	if m := w.threadMarks(); m != nil {
		m.ThreadFollow(ch, root, on)
	}
	kind := "thread_unsubscribed"
	if on {
		kind = "thread_subscribed"
	}
	w.pushAll([]any{threadEvent(kind, ch, root, read), state})
	return okMap()
}

func threadEvent(kind, ch, root, read string) map[string]any {
	return map[string]any{"type": kind, "subscription": map[string]any{"type": "thread", "channel": ch, "thread_ts": root, "last_read": read, "active": kind != "thread_unsubscribed"}, "event_ts": read}
}

func (w *World) threadStateLocked() map[string]any {
	threads, _ := w.threadUnreadsLocked()
	_, mentions := w.mentionItemsLocked()
	return map[string]any{"type": "update_thread_state", "org_wide": true, "has_unreads": threads > 0, "mention_count": mentions, "unread_count": threads}
}

// repliedLocked is what a new reply tells the client of its thread, besides
// the message: it may be followed only now, and unread.
func (w *World) repliedLocked(ch string, root *slack.Message) []any {
	if w.custom == nil || !w.followsLocked(ch, root) {
		return nil
	}
	return []any{threadEvent("thread_subscribed", ch, root.TS, w.threadReadLocked(ch, root.TS)), w.threadStateLocked()}
}

// answeredLocked is the notification Slack's server sends of an answer in a thread the
// viewer follows: the client makes none of a reply that doesn't mention them. The client
// decides the rest here (ui/notify_followed.go), and writes it.
func (w *World) answeredLocked(ch string, m slack.Message, root *slack.Message) []any {
	if w.custom == nil || m.User == SelfID || !w.followsLocked(ch, root) {
		return nil
	}
	return []any{map[string]any{"type": "desktop_notification", "title": w.custom.TeamName, "subtitle": "", "content": m.Text, "channel": ch,
		"msg": m.TS, "ts": m.TS, "thread_ts": root.TS, "user": m.User, "is_shared": false, "is_channel_invite": false, "event_ts": m.TS}}
}

// keptSubsLocked are the marks that stay for the next start.
func (w *World) keptSubsLocked() map[string]threadSub {
	keys := make([]string, 0, len(w.subs))
	for k := range w.subs {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(x, y string) int { return cmp.Compare(w.subs[y].At, w.subs[x].At) })
	out := map[string]threadSub{}
	for _, k := range keys[:min(len(keys), threadsKept)] {
		out[k] = w.subs[k]
	}
	return out
}
