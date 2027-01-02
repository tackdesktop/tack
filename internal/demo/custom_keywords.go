package demo

import (
	"encoding/json"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/slack"
)

// The viewer's Channel keywords (Preferences, Notifications): somebody's message with
// one of them is a mention, in the conversation's number and in Activity. Slack's
// server sees to that; the service behind a custom workspace has never heard of them.

const keywordsPref = "global_keywords"

// keywordsFor is how old a message may be to be put in Activity for a keyword as it
// is loaded.
const keywordsFor = 14 * 24 * time.Hour

// learnKeywords takes the keywords from the account's preferences.
func (w *World) learnKeywords() {
	if w.custom == nil {
		return
	}
	raw, _ := w.fs.Pref("all_notifications_prefs")
	text, _ := raw.(string)
	var p struct {
		Global struct {
			Keywords string `json:"global_keywords"`
		} `json:"global"`
	}
	_ = json.Unmarshal([]byte(text), &p)
	w.setKeywords(p.Global.Keywords)
}

func (w *World) setKeywords(list string) {
	var words []string
	for _, k := range strings.Split(list, ",") {
		if k = strings.TrimSpace(k); k != "" {
			words = append(words, k)
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.keywords = words
}

// keywordsAsked follows the viewer changing them.
func (w *World) keywordsAsked(f url.Values) {
	if list, asked := notifyPref(f, keywordsPref); asked && f.Get("global") == "true" {
		w.setKeywords(list)
	}
}

// keywordLocked: m, in the conversation ch, is a mention for a word in it. An app's
// never is, nor is one that is to the viewer already.
func (w *World) keywordLocked(ch string, m *slack.Message) bool {
	if len(w.keywords) == 0 || m.User == SelfID || m.BotID != "" || m.Hidden || m.Subtype != "" && m.Subtype != "thread_broadcast" {
		return false
	}
	if c, ok := w.convLocked(ch); !ok || c.IsIM || c.IsMPIM {
		return false
	}
	return len(richtext.LocateHighlightWords(m.Text, w.keywords, false)) > 0
}

// mineLocked: m calls the viewer, by name, with everybody, with a group of theirs or
// with a keyword.
func (w *World) mineLocked(ch string, m *slack.Message) bool {
	return textMentionsSelf(m.Text) || w.custom != nil && (w.mentionsMyGroup(m.Text) || w.keywordLocked(ch, m))
}

// keywordItemsLocked puts in Activity the messages with a keyword among those just
// loaded: nobody else tells of them. It reports whether there were any.
func (w *World) keywordItemsLocked(ch, root string, ms []slack.Message) (some bool) {
	if len(w.keywords) == 0 {
		return false
	}
	since := microTS(time.Now().Add(-keywordsFor).UnixMicro())
	for i := range ms {
		m := &ms[i]
		if tsBefore(m.TS, since) || textMentionsSelf(m.Text) || w.mentionsMyGroup(m.Text) || !w.keywordLocked(ch, m) {
			continue
		}
		id := activityID("keyword", ch, m.TS, "")
		if slices.ContainsFunc(w.activity, func(e *actEntry) bool { return e.id == id }) {
			continue
		}
		some = true
		w.addActivityLocked("keyword", ch, m.TS, root, m.User, "")
		e := w.activity[0]
		e.Unread, e.Archived = !w.activityReadLocked(id, e.Type, ch, m.TS, root), w.cleared[id] != 0
	}
	if some {
		sort.SliceStable(w.activity, func(i, j int) bool { return tsBefore(w.activity[j].FeedTS, w.activity[i].FeedTS) })
	}
	return some
}
