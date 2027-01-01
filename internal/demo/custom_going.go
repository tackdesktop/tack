package demo

import (
	"bytes"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/fakeslack"
	"github.com/some-du6e/clack/internal/slack"
)

// A message leaves its draft as it is sent, and the service has its own time to take it:
// with a big file, minutes. What is on its way when the app closes is held by the next
// run until the service says whether it has it: if it doesn't, it is a draft again. Before
// that it is nowhere to be seen, or one that arrived would be sent twice.

// goingOut is a message of the viewer's that the service didn't take yet.
type goingOut struct {
	draft  fakeslack.Draft // what it is if it doesn't arrive
	users  []string        // who is in its conversation, when it may not be one yet
	try    string          // the service's name for it
	failed time.Time       // when it was refused, zero until then
}

// heldBack is one of the last run that nobody knows whether it arrived.
type heldBack struct {
	goingOut
	key int
}

// Queued is a message that the client has, and didn't give to the workspace yet: one goes
// at a time.
type Queued struct {
	Channel, Thread, Text, ID string
	Broadcast                 bool
	Blocks                    json.RawMessage
}

// Unsent is a message that was on its way when the app closed.
type Unsent struct {
	Channel, Thread, Try string
	Since                time.Time // not before it was sent
	key                  int
}

// inTheField is how long a message that was refused takes to be a draft by itself: the
// client puts it back where it was written.
const inTheField = 5 * time.Second

// SetQueue has queue tell what the client didn't give to the workspace yet.
func (w *World) SetQueue(queue func() []Queued) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.queued = queue
}

// going notes that m is on its way with the uploads ids; gone is to be called with what
// the service said.
func (w *World) going(ch string, m slack.Message, broadcast bool, ids []string) (gone func(error)) {
	if w.custom == nil || w.custom.Remote == nil {
		return func(error) {}
	}
	g := newGoing(ch, m, broadcast, ids)
	w.mu.Lock()
	defer w.mu.Unlock()
	g.users = w.peopleLocked(ch)
	if w.onWay == nil {
		w.onWay = map[string]goingOut{}
	}
	w.ways++
	key := orStr(m.ClientMsgID, "way-"+strconv.Itoa(w.ways))
	w.onWay[key] = g
	return func(err error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		g, ok := w.onWay[key]
		switch {
		case !ok:
		case err != nil:
			g.failed = time.Now()
			w.onWay[key] = g
		default: // those refused there before it were written again, or given up
			to := destOf(g.draft)
			for k, o := range w.onWay {
				if k == key || !o.failed.IsZero() && destOf(o.draft) == to {
					delete(w.onWay, k)
				}
			}
		}
	}
}

func newGoing(ch string, m slack.Message, broadcast bool, ids []string) goingOut {
	to := map[string]any{"channel_id": ch}
	if m.ThreadTS != "" {
		to["thread_ts"] = m.ThreadTS
		if broadcast {
			to["broadcast"] = true
		}
	}
	dest, _ := json.Marshal([]any{to})
	now := time.Now()
	return goingOut{try: m.ClientMsgID, draft: fakeslack.Draft{Blocks: draftBlocks(m), Destinations: dest, FileIDs: slices.Clone(ids),
		DateCreated: now.Unix(), LastUpdatedTS: strconv.FormatInt(now.UnixMilli(), 10)}}
}

// peopleLocked is who else is in a chat, nobody for a channel. w.mu is held.
func (w *World) peopleLocked(ch string) []string {
	c, ok := w.convLocked(ch)
	switch {
	case !ok:
		return nil
	case c.IsIM:
		return []string{c.User}
	case c.IsMPIM:
		return slices.DeleteFunc(slices.Clone(c.Members), func(id string) bool { return id == SelfID })
	}
	return nil
}

// draftBlocks is what m says as its draft had it.
func draftBlocks(m slack.Message) json.RawMessage {
	if _, rest := slack.CutQuote(m.Blocks); len(rest) > 0 {
		return rest
	}
	if len(m.Blocks) > 0 {
		return m.Blocks
	}
	if m.Text == "" {
		return json.RawMessage("[]")
	}
	b, _ := json.Marshal([]any{map[string]any{"type": "rich_text", "elements": []any{
		map[string]any{"type": "rich_text_section", "elements": []any{map[string]any{"type": "text", "text": m.Text}}}}}})
	return b
}

// SentAs says by what name the service knows the message clientMsgID, which is on its way.
func (w *World) SentAs(clientMsgID, try string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if g, ok := w.onWay[clientMsgID]; ok {
		g.try = try
		w.onWay[clientMsgID] = g
	}
}

// Settle waits for what is on its way, for as long as most, and is how many didn't get an
// answer. What is refused from now on is kept, for nobody will put it back where it was
// written; and so are, in the end, the files: the app is about to close.
func (w *World) Settle(most time.Duration) int {
	w.mu.Lock()
	w.ending = time.Now()
	w.mu.Unlock()
	for end := time.Now().Add(most); ; time.Sleep(20 * time.Millisecond) {
		queue := w.queue()
		w.mu.Lock()
		n := len(slices.DeleteFunc(queue, func(q Queued) bool { _, on := w.onWay[q.ID]; return on }))
		for _, g := range w.onWay {
			if g.failed.IsZero() {
				n++
			}
		}
		if n == 0 || !time.Now().Before(end) {
			w.leaving = true
			w.mu.Unlock()
			return n
		}
		w.mu.Unlock()
	}
}

func (w *World) queue() []Queued {
	w.mu.Lock()
	queued := w.queued
	w.mu.Unlock()
	if queued == nil {
		return nil
	}
	return slices.DeleteFunc(queued(), func(q Queued) bool {
		return w.custom == nil || w.custom.Local != nil && w.custom.Local(q.Channel)
	})
}

// waysOut are the messages the service didn't take, oldest first: on their way, in the
// client's queue, or refused as the app was closing.
func (w *World) waysOut() []goingOut {
	queue := w.queue()
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []goingOut
	for _, g := range w.onWay {
		if g.failed.IsZero() || !w.ending.IsZero() && w.ending.Sub(g.failed) < inTheField {
			out = append(out, g)
		}
	}
	slices.SortFunc(out, func(a, b goingOut) int { return strings.Compare(a.draft.LastUpdatedTS, b.draft.LastUpdatedTS) })
	for _, q := range queue {
		if _, on := w.onWay[q.ID]; on {
			continue
		}
		g := newGoing(q.Channel, slack.Message{Text: q.Text, Blocks: q.Blocks, ThreadTS: q.Thread, ClientMsgID: q.ID}, q.Broadcast, nil)
		g.users = w.peopleLocked(q.Channel)
		out = append(out, g)
	}
	return out
}

// isDraft reports whether d is g before it was sent, or after it was refused: then also
// with what was written since.
func (g goingOut) isDraft(d fakeslack.Draft) bool {
	if d.DateScheduled != 0 {
		return false
	}
	if len(g.draft.FileIDs) > 0 && slices.ContainsFunc(d.FileIDs, func(id string) bool { return slices.Contains(g.draft.FileIDs, id) }) {
		return true
	}
	if destOf(d) != destOf(g.draft) {
		return false
	}
	return len(g.draft.FileIDs) == 0 && bytes.Equal(d.Blocks, g.draft.Blocks) || g.wasPutBack(d)
}

// wasPutBack reports whether d was written after g was refused.
func (g goingOut) wasPutBack(d fakeslack.Draft) bool {
	at, err := strconv.ParseInt(d.LastUpdatedTS, 10, 64)
	return err == nil && !g.failed.IsZero() && at >= g.failed.UnixMilli()
}

func destOf(d fakeslack.Draft) (to struct{ Channel, Thread string }) {
	var all []struct {
		Channel string `json:"channel_id"`
		Thread  string `json:"thread_ts"`
	}
	if json.Unmarshal(d.Destinations, &all) == nil && len(all) > 0 {
		to.Channel, to.Thread = all[0].Channel, all[0].Thread
	}
	return to
}

// keptDrafts are the drafts as the state has them: what the service didn't take too.
func (w *World) keptDrafts() (out []keptDraft) {
	ways := w.waysOut()
	for _, d := range w.fs.KeptDrafts() {
		k := w.noteDraft(d)
		if i := slices.IndexFunc(ways, func(g goingOut) bool { return g.isDraft(d) }); i >= 0 {
			if g := ways[i]; !g.wasPutBack(d) || bytes.Equal(d.Blocks, g.draft.Blocks) { // not what was written since
				k.Going, k.Users = g.try, g.users
			}
			ways = slices.Delete(ways, i, i+1)
		}
		if d.DateScheduled == 0 && (len(d.FileIDs) == 0 || len(k.Files) > 0 || d.Written()) {
			out = append(out, k)
		}
	}
	for _, g := range append(ways, w.heldOut()...) {
		if k := w.noteDraft(g.draft); len(k.Files) > 0 || g.draft.Written() {
			k.Going, k.Users = g.try, g.users
			out = append(out, k)
		}
	}
	return out
}

// hold keeps a message of the last run until UnsentKnown.
func (w *World) hold(d fakeslack.Draft, users []string, try string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ways++
	w.held = append(w.held, heldBack{goingOut{draft: d, users: users, try: try}, w.ways})
}

// dropHeld takes out of what is held the files that lost says are gone.
func (w *World) dropHeld(lost func(fakeslack.UploadedFile) bool) {
	w.mu.Lock()
	all := slices.Clone(w.held)
	w.mu.Unlock()
	all = slices.DeleteFunc(all, func(h heldBack) bool { return len(h.draft.FileIDs) == 0 })
	for _, h := range all {
		ids := slices.DeleteFunc(slices.Clone(h.draft.FileIDs), func(id string) bool {
			f, ok := w.fs.File(id)
			return !ok || lost(f)
		})
		w.mu.Lock()
		if i := slices.IndexFunc(w.held, func(o heldBack) bool { return o.key == h.key }); i >= 0 {
			if w.held[i].draft.FileIDs = ids; len(ids) == 0 && !h.draft.Written() {
				w.held = slices.Delete(w.held, i, i+1)
			}
		}
		w.mu.Unlock()
	}
}

func (w *World) heldOut() (out []goingOut) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, h := range w.held {
		out = append(out, h.goingOut)
	}
	return out
}

// Unsent are the messages that were on their way when the last run ended.
func (w *World) Unsent() (out []Unsent) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, h := range w.held {
		to := destOf(h.draft)
		out = append(out, Unsent{Channel: to.Channel, Thread: to.Thread, Try: h.try, Since: time.Unix(h.draft.DateCreated, 0), key: h.key})
	}
	return out
}

// UnsentKnown ends the doubt about one of Unsent: it arrived, or it is a draft.
func (w *World) UnsentKnown(u Unsent, arrived bool) {
	w.mu.Lock()
	i := slices.IndexFunc(w.held, func(h heldBack) bool { return h.key == u.key })
	if i < 0 {
		w.mu.Unlock()
		return
	}
	h := w.held[i]
	w.held = slices.Delete(w.held, i, i+1)
	_, known := w.convLocked(u.Channel)
	w.mu.Unlock()
	if arrived {
		for _, id := range h.draft.FileIDs {
			w.fs.Forget(id)
		}
		return
	}
	d := h.draft
	if !known && len(h.users) > 0 { // a chat that wasn't made in the end: it is to the people
		d.Destinations, _ = json.Marshal([]any{map[string]any{"user_ids": h.users}})
	}
	w.fs.KeepDraft(d)
}
