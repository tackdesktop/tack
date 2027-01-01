package demo

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/fakeslack"
	"github.com/some-du6e/clack/internal/slack"
)

// A message leaves its draft as it is sent, and the service has its own time to take it:
// with a big file, minutes. What is on its way when the app closes is a draft in the next
// run, unless the service has it after all.

// goingOut is a message of the viewer's with no answer yet.
type goingOut struct {
	draft fakeslack.Draft // what it is if it doesn't arrive
	try   string          // the service's name for it
}

// cameBack is a draft of this run that was on its way when the last one ended.
type cameBack struct {
	try, updated string
}

// Unsent is a message that was on its way when the app closed, and is a draft now.
type Unsent struct {
	Draft, Channel, Thread, Try string
}

// going notes that m is on its way with the uploads ids; gone is to be called when the
// service answered, whatever it said.
func (w *World) going(ch string, m slack.Message, broadcast bool, ids []string) (gone func()) {
	if w.custom == nil || w.custom.Remote == nil {
		return func() {}
	}
	to := map[string]any{"channel_id": ch}
	if m.ThreadTS != "" {
		to["thread_ts"] = m.ThreadTS
		if broadcast {
			to["broadcast"] = true
		}
	}
	dest, _ := json.Marshal([]any{to})
	now := time.Now()
	d := fakeslack.Draft{Blocks: draftBlocks(m), Destinations: dest, FileIDs: slices.Clone(ids), DateCreated: now.Unix(),
		LastUpdatedTS: strconv.FormatInt(now.UnixMilli(), 10)}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.onWay == nil {
		w.onWay = map[string]goingOut{}
	}
	w.ways++
	key := orStr(m.ClientMsgID, "way-"+strconv.Itoa(w.ways))
	w.onWay[key] = goingOut{draft: d, try: m.ClientMsgID}
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		delete(w.onWay, key)
	}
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
// answer. Their files are kept from then on: the app is about to close.
func (w *World) Settle(most time.Duration) int {
	for end := time.Now().Add(most); ; time.Sleep(20 * time.Millisecond) {
		w.mu.Lock()
		n := len(w.onWay)
		if n == 0 || !time.Now().Before(end) {
			w.leaving = true
			w.mu.Unlock()
			return n
		}
		w.mu.Unlock()
	}
}

// waysOut are the messages that are on their way and aren't drafts too, oldest first.
func (w *World) waysOut() []goingOut {
	drafts := w.fs.KeptDrafts()
	w.mu.Lock()
	out := slices.Collect(maps.Values(w.onWay))
	w.mu.Unlock()
	out = slices.DeleteFunc(out, func(g goingOut) bool {
		return slices.ContainsFunc(drafts, func(d fakeslack.Draft) bool {
			if len(g.draft.FileIDs) > 0 {
				return slices.ContainsFunc(d.FileIDs, func(id string) bool { return slices.Contains(g.draft.FileIDs, id) })
			}
			return bytes.Equal(d.Blocks, g.draft.Blocks) && destOf(d) == destOf(g.draft)
		})
	})
	slices.SortFunc(out, func(a, b goingOut) int {
		return strings.Compare(a.draft.LastUpdatedTS, b.draft.LastUpdatedTS)
	})
	return out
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

// Unsent are the drafts that were on their way when the last run ended, and that nobody
// wrote in since.
func (w *World) Unsent() (out []Unsent) {
	for _, d := range w.fs.KeptDrafts() {
		if try := w.tryOfDraft(d); try != "" {
			to := destOf(d)
			out = append(out, Unsent{Draft: d.ID, Channel: to.Channel, Thread: to.Thread, Try: try})
		}
	}
	return out
}

func (w *World) tryOfDraft(d fakeslack.Draft) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if c, ok := w.back[d.ID]; ok && c.updated == d.LastUpdatedTS {
		return c.try
	}
	return ""
}

// UnsentKnown ends the doubt about one of Unsent: it arrived, and then it isn't a draft, or
// it didn't.
func (w *World) UnsentKnown(u Unsent, arrived bool) {
	if d, ok := w.fs.DraftOf(u.Draft); arrived && ok && w.tryOfDraft(d) == u.Try {
		w.fs.DraftSent(u.Draft)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.back, u.Draft)
}
