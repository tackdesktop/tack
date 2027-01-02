package demo

import (
	"encoding/json"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/some-du6e/clack/internal/fakeslack"
	"github.com/some-du6e/clack/internal/slack"
)

// Later is what a Remote may also keep: messages to be sent at a time, and
// what the viewer saved. An error refuses the action.
type Later interface {
	// Schedule has the service send a draft's message at a time, or changes
	// the one it already has for that draft.
	Schedule(draft, ch, thread string, m slack.Message, files []Upload, at time.Time) error
	// Unschedule takes the draft's message back.
	Unschedule(draft string) error
	Scheduled(draft string) bool
	Save(ch, ts string, on bool) error
}

// Profiles is what a Remote may also tell about a person: the full
// profile's fields.
type Profiles interface {
	Profile(user string) []ProfileField
}

// ProfileField is one line of a full profile: Text, or People.
type ProfileField struct {
	Section    string // CONTACT, PEOPLE or ADDITIONAL_INFO
	Key, Label string
	Text       string
	People     []string
}

func (w *World) later() Later {
	if w.custom == nil || w.custom.ReadOnly {
		return nil
	}
	l, _ := w.custom.Remote.(Later)
	return l
}

type draftDest struct {
	Channel string   `json:"channel_id"`
	Users   []string `json:"user_ids"`
	Thread  string   `json:"thread_ts"`
}

func (w *World) laterAPI(method string, f url.Values) (out any, handled bool) {
	if method == "users.profile.getSections" {
		return w.fullProfile(f.Get("user")), true
	}
	l := w.later()
	if l == nil {
		if w.custom.Remote != nil && method == "drafts.update" && f.Get("date_scheduled") != "" && f.Get("date_scheduled") != "0" {
			return failMap("restricted_action"), true // nobody would send it
		}
		return nil, false
	}
	id := f.Get("draft_id")
	if method == "drafts.update" || method == "drafts.delete" {
		defer w.planning(id)()
		defer func() { // in its turn too: the next one reads it
			if !handled {
				out, handled = w.fs.Handle(method, f), true
			}
		}()
	}
	switch method {
	case "drafts.update":
		at, _ := strconv.ParseInt(f.Get("date_scheduled"), 10, 64)
		if d, ok := w.fs.DraftOf(id); ok && f.Get("date_scheduled") == "" && l.Scheduled(id) {
			at = d.DateScheduled // what it says changes, and nothing was said of when it goes
		}
		if at <= 0 {
			if l.Scheduled(id) && l.Unschedule(id) != nil {
				return failMap("restricted_action"), true
			}
			return nil, false
		}
		d, ok := w.fs.DraftOf(id)
		if !ok {
			return failMap("draft_not_found"), true
		}
		for k, to := range map[string]*json.RawMessage{"blocks": &d.Blocks, "destinations": &d.Destinations} {
			if v := f.Get(k); v != "" {
				*to = json.RawMessage(v)
			}
		}
		var files []string
		_ = json.Unmarshal([]byte(orStr(f.Get("file_ids"), "[]")), &files)
		var to []draftDest
		if json.Unmarshal(d.Destinations, &to) != nil || len(to) != 1 || at <= time.Now().Unix() {
			return failMap("restricted_action"), true
		}
		ups, ok := w.uploads(files)
		if !ok {
			return failMap("file_not_found"), true
		}
		ch := to[0].Channel
		if ch == "" && w.custom.Start != nil {
			ch, _ = w.custom.Start(to[0].Users)
		}
		if f.Has("attachments") {
			d.Attachments = json.RawMessage(f.Get("attachments"))
		}
		if ch == "" || l.Schedule(id, ch, to[0].Thread, slack.Message{Blocks: w.withGIFs(d.Blocks, d.Attachments)}, ups, time.Unix(at, 0)) != nil {
			return failMap("restricted_action"), true
		}
	case "drafts.delete":
		if l.Scheduled(id) && l.Unschedule(id) != nil {
			return failMap("restricted_action"), true
		}
	case "saved.add", "saved.delete":
		if t := f.Get("item_type"); t != "" && t != "message" {
			return nil, false
		}
		ch, ts := f.Get("item_id"), f.Get("ts")
		w.mu.Lock()
		has := w.saved[ch+"/"+ts] != nil
		w.mu.Unlock()
		if has == (method == "saved.add") {
			return nil, false // the plain answer: already saved, or not saved
		}
		if l.Save(ch, ts, method == "saved.add") != nil {
			return failMap("restricted_action"), true
		}
	}
	return nil, false
}

// planning waits for a draft's turn to be scheduled, or let go of. While the files of one are
// on their way the service doesn't have it yet: another time for it would be another message,
// and one that is deleted would go out all the same.
func (w *World) planning(draft string) (done func()) {
	turn, _ := w.plans.LoadOrStore(draft, &sync.Mutex{})
	turn.(*sync.Mutex).Lock()
	return turn.(*sync.Mutex).Unlock
}

// AddScheduled brings a message scheduled on another device, or in another run.
func (w *World) AddScheduled(ch, thread string, m slack.Message, at time.Time) (draft string) {
	dest, _ := json.Marshal([]draftDest{{Channel: ch, Thread: thread, Users: []string{}}})
	return w.fs.KeepDraft(fakeslack.Draft{Blocks: orBlocks(m.Blocks), FileIDs: w.keepFiles(m.Files), Destinations: dest, DateScheduled: at.Unix(), IsFromComposer: true})
}

// ChangeScheduled is one changed there: what it is (nil: as it was) and its time.
func (w *World) ChangeScheduled(draft string, m *slack.Message, at time.Time) {
	if m == nil {
		w.fs.ChangeDraft(draft, nil, nil, at.Unix())
		return
	}
	w.fs.ChangeDraft(draft, orBlocks(m.Blocks), w.keepFiles(m.Files), at.Unix())
}

func orBlocks(b json.RawMessage) json.RawMessage {
	if len(b) == 0 {
		return json.RawMessage("[]")
	}
	return b
}

// keepFiles has files the service has already among the drafts'.
func (w *World) keepFiles(files []slack.File) (ids []string) {
	for _, f := range files {
		w.fs.KeepFileOf(f)
		ids = append(ids, f.ID)
	}
	return ids
}

// ScheduledSent ends a scheduled message's draft: it went out, or was taken
// back elsewhere.
func (w *World) ScheduledSent(draft string) { w.fs.DraftSent(draft) }

// SyncSaved brings what the viewer saved on other devices: the messages, by
// conversation and ts, with when each was saved. What came from there before
// and isn't in all any more goes; partial says all may leave some out.
func (w *World) SyncSaved(all map[[2]string]int64, partial bool) {
	var evs []map[string]any
	w.mu.Lock()
	for k, at := range all {
		key := k[0] + "/" + k[1]
		if it := w.saved[key]; it != nil {
			it.remote = true
			continue
		}
		if _, ok := w.convLocked(k[0]); !ok {
			continue
		}
		it := &savedItem{ch: k[0], ts: k[1], todo: "saved", created: at, remote: true}
		w.saved[key] = it
		evs = append(evs, map[string]any{"type": "saved_added", "saved": it.json(), "event_ts": microTS(w.now().UnixMicro())})
	}
	for key, it := range w.saved {
		if _, still := all[[2]string{it.ch, it.ts}]; it.remote && !still && !partial {
			delete(w.saved, key)
			evs = append(evs, map[string]any{"type": "saved_deleted", "saved": it.json(), "event_ts": microTS(w.now().UnixMicro())})
		}
	}
	w.mu.Unlock()
	for _, ev := range evs {
		w.fs.Push(ev)
	}
}

// SetEmoji adds the organisation's own emoji, by name with a picture's
// address.
func (w *World) SetEmoji(all map[string]string) {
	var fresh []string
	w.mu.Lock()
	next := map[string]string{} // emoji.list may be writing out the old one
	for n, u := range w.ws.Emoji {
		next[n] = u
	}
	for n, u := range all {
		if next[n] != u {
			next[n], fresh = u, append(fresh, n)
		}
	}
	w.ws.Emoji = next
	w.mu.Unlock()
	for _, n := range fresh {
		w.fs.Push(map[string]any{"type": "emoji_changed", "subtype": "add", "name": n, "value": all[n]})
	}
}

func (w *World) fullProfile(user string) any {
	var fields []ProfileField
	if p, ok := w.custom.Remote.(Profiles); ok {
		fields = p.Profile(user)
	}
	secs := []any{}
	for _, s := range [][2]string{{"CONTACT", "Contact information"}, {"PEOPLE", "People"}, {"ADDITIONAL_INFO", "About me"}} {
		els := []any{}
		for i, f := range fields {
			if f.Section != s[0] || f.Text == "" && len(f.People) == 0 {
				continue
			}
			id := "Pe" + s[0] + strconv.Itoa(i)
			e := map[string]any{"id": user + ":section:Ps" + s[0] + ":" + id, "hint": "", "isFilterable": false, "isScimManaged": true, "isHidden": false,
				"isMissing": false, "label": f.Label, "order": i, "type": "TEXT", "elementKey": f.Key, "elementId": id, "legacyFieldId": "",
				"permissions": map[string]any{"ui": false}, "defaultVisibility": "INTERNAL", "__typename": "ProfileTextElement", "text": f.Text}
			if len(f.People) > 0 {
				e["type"], e["__typename"], e["persons"] = "PERSON", "ProfilePersonElement", f.People
				delete(e, "text")
			}
			els = append(els, e)
		}
		if len(els) > 0 {
			secs = append(secs, map[string]any{"id": user + ":section:Ps" + s[0], "sectionId": "Ps" + s[0], "label": s[1], "order": len(secs), "type": s[0],
				"canEdit": false, "profileElements": els, "__typename": "ProfileSection"})
		}
	}
	return okMap("result", map[string]any{"data": map[string]any{"user": map[string]any{
		"id": user, "isSelf": user == SelfID, "profileSections": secs, "__typename": "User"}}})
}
