package demo

import (
	"encoding/json"
	"log"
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
	failed time.Time       // when it was refused, zero until then: only what the client may not have
	again  bool            // it was refused before, and put in the field, where it may be still
	field  json.RawMessage // what the field got then
	taken  time.Time       // when the service took it
}

// heldBack is one of the last run that nobody knows whether it arrived.
type heldBack struct {
	goingOut
	key int
}

// Queued is a message that was sent in the client and didn't arrive, as far as it knows:
// it waits for the ones before it, or it is in the list as one that failed.
type Queued struct {
	Channel, Thread, Text, ID string
	Broadcast                 bool
	Blocks                    json.RawMessage
	At                        time.Time // when it was sent
	Failed                    bool
	Back                      bool            // it failed, and was put in the field again
	Written                   json.RawMessage // what the field got then, where a name may be as it was typed
}

// Unsent is a message that was on its way when the app closed.
type Unsent struct {
	Channel, Thread, Try string
	Since                time.Time // not before it was sent
	Users                []string  // who it is to, where Channel may be of that run only
	key                  int
}

// inTheField is how long files that were refused take to be a draft's again: the client
// puts them back where they were.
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
	for _, q := range w.queue() {
		if q.ID != "" && q.ID == m.ClientMsgID && q.Back {
			g.again, g.field = true, q.Written
		}
	}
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
		delete(w.onWay, key)
		now := time.Now()
		for k, o := range w.onWay {
			if !o.failed.IsZero() && w.ending.IsZero() && now.Sub(o.failed) > inTheField {
				delete(w.onWay, k)
			}
		}
		if ok && err == nil && g.again { // the field is emptied when it is next drawn, if it is
			g.taken = now
			w.took = append(w.took, g)
		}
		// the client has a text that was refused, and says so (Queued), unless it is closing
		if ok && err != nil && (!w.ending.IsZero() || len(ids) > 0) {
			g.failed = now
			w.onWay[key] = g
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
	blocks, gifs := slack.CutGIFs(draftBlocks(m))
	if len(blocks) == 0 {
		blocks = json.RawMessage("[]")
	}
	return goingOut{try: m.ClientMsgID, draft: fakeslack.Draft{Blocks: blocks, Attachments: gifs, Destinations: dest, FileIDs: slices.Clone(ids),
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

// draftBlocks is what m says, and answers, as its draft had it.
func draftBlocks(m slack.Message) json.RawMessage {
	answers, said := slack.CutQuote(m.Blocks)
	if len(said) > 0 || answers != "" && m.Text == "" {
		return m.Blocks
	}
	if answers != "" {
		_, who, text := slack.Quoted(m.Blocks)
		return slack.WithQuote(slack.QuoteBlock(answers, who, text), draftBlocks(slack.Message{Text: m.Text}))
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
		n := len(slices.DeleteFunc(slices.Clone(queue), func(q Queued) bool { _, on := w.onWay[q.ID]; return on || q.Failed }))
		for _, g := range w.onWay {
			if g.failed.IsZero() {
				n++
			}
		}
		if n == 0 || !time.Now().Before(end) {
			for _, q := range queue {
				if _, on := w.onWay[q.ID]; !on && !q.Failed && q.Text == "" && len(q.Blocks) == 0 {
					log.Print("demo: a message that is only a file, which wasn't read in time, isn't kept")
				}
			}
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
// client's queue, or refused. back are those that were put in the field again.
func (w *World) waysOut() (out, back []goingOut) {
	queue := w.queue()
	w.mu.Lock()
	defer w.mu.Unlock()
	sent := map[string]time.Time{}
	for _, q := range queue {
		sent[q.ID] = q.At
	}
	for id, g := range w.onWay {
		if g.failed.IsZero() || !w.ending.IsZero() && w.ending.Sub(g.failed) < inTheField {
			g.since(sent[id])
			out = append(out, g)
		}
	}
	for _, q := range queue {
		if _, on := w.onWay[q.ID]; on {
			continue
		}
		g := newGoing(q.Channel, slack.Message{Text: q.Text, Blocks: q.Blocks, ThreadTS: q.Thread, ClientMsgID: q.ID}, q.Broadcast, nil)
		g.users, g.field = w.peopleLocked(q.Channel), q.Written
		g.since(q.At)
		if q.Failed && q.Back {
			back = append(back, g)
		} else {
			out = append(out, g)
		}
	}
	slices.SortStableFunc(out, func(a, b goingOut) int { return strings.Compare(a.draft.LastUpdatedTS, b.draft.LastUpdatedTS) })
	return out, back
}

// since says when g was first sent, when that is known: Teams is asked from then on.
func (g *goingOut) since(at time.Time) {
	if !at.IsZero() {
		g.draft.DateCreated, g.draft.LastUpdatedTS = at.Unix(), strconv.FormatInt(at.UnixMilli(), 10)
	}
}

// isDraft reports whether d is g: before it was sent, or after it was refused.
func (g goingOut) isDraft(d fakeslack.Draft) bool {
	if d.DateScheduled != 0 {
		return false
	}
	if len(g.draft.FileIDs) > 0 {
		return slices.ContainsFunc(d.FileIDs, func(id string) bool { return slices.Contains(g.draft.FileIDs, id) })
	}
	return len(d.FileIDs) == 0 && destOf(d) == destOf(g.draft) && g.says(d)
}

// inside reports whether what g says is in d, with more or not.
func (g goingOut) inside(d fakeslack.Draft) bool {
	if d.DateScheduled != 0 || destOf(d) != destOf(g.draft) {
		return false
	}
	has := slack.Said("", d.Blocks)
	return slack.Within(slack.Said("", g.draft.Blocks), has) || slack.Within(slack.Said("", g.field), has)
}

// says reports whether d has g's words and GIFs, and answers the same message.
func (g goingOut) says(d fakeslack.Draft) bool {
	has := allOf(d.Blocks, d.Attachments)
	return has == allOf(g.draft.Blocks, g.draft.Attachments) || len(g.field) > 0 && has == allOf(g.field, g.draft.Attachments)
}

// allOf is what a draft with these has, to compare.
func allOf(blocks, attachments json.RawMessage) [3]string {
	answers, rest := slack.CutQuote(blocks)
	words, gifs := slack.Unnamed(rest), slack.Unnamed(slack.WithGIFs(nil, attachments))
	if words == "[]" || words == "null" {
		words = ""
	}
	return [3]string{answers, words, gifs}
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

// stillOut are the messages of back that only the list has, with ways: what one says may be
// in the field, as it was or in something longer, or in a message that went after it.
func stillOut(ways, back []goingOut, drafts []fakeslack.Draft) []goingOut {
	later := slices.Clone(ways)
	for _, g := range slices.Backward(back) {
		if !slices.ContainsFunc(drafts, g.inside) && !slices.ContainsFunc(later, func(o goingOut) bool {
			return o.draft.LastUpdatedTS > g.draft.LastUpdatedTS && g.inside(o.draft)
		}) {
			ways = append(ways, g)
		}
		later = append(later, g)
	}
	return ways
}

// notTaken are drafts without what the service took from them, sent again with Retry: the
// field is emptied when it is next drawn, and it may not be.
func (w *World) notTaken(drafts []fakeslack.Draft) []fakeslack.Draft {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.took = slices.DeleteFunc(w.took, func(g goingOut) bool {
		return time.Since(g.taken) > time.Minute && !slices.ContainsFunc(drafts, g.isDraft)
	})
	return slices.DeleteFunc(drafts, func(d fakeslack.Draft) bool {
		return slices.ContainsFunc(w.took, func(g goingOut) bool {
			at, err := strconv.ParseInt(d.LastUpdatedTS, 10, 64)
			return g.isDraft(d) && err == nil && at <= g.taken.UnixMilli()
		})
	})
}

// keptDrafts are the drafts as the state has them: what the service didn't take too.
func (w *World) keptDrafts() (out []keptDraft) {
	ways, back := w.waysOut()
	drafts := w.notTaken(w.fs.KeptDrafts())
	ways = stillOut(ways, back, drafts)
	back = append(back, ways...)
	for _, d := range drafts {
		k := w.noteDraft(d)
		if i := slices.IndexFunc(ways, func(g goingOut) bool { return g.isDraft(d) }); i >= 0 {
			ways = slices.Delete(ways, i, i+1)
		}
		if i := slices.IndexFunc(back, func(g goingOut) bool { return g.isDraft(d) && g.says(d) }); i >= 0 { // not what was written since
			k.Going, k.Users = back[i].try, back[i].users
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
		out = append(out, Unsent{Channel: to.Channel, Thread: to.Thread, Try: h.try, Since: time.Unix(h.draft.DateCreated, 0), Users: slices.Clone(h.users), key: h.key})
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
