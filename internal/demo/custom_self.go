package demo

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Settings is what a Remote may also do: the viewer's own status, what is
// muted or left unread, and a group's people. An error refuses the action.
type Settings interface {
	Away(on bool) error
	Status(text, emoji string, until time.Time) error
	// Snooze pauses notifications until a time; the zero time ends it.
	Snooze(until time.Time) error
	// Notify is what of a conversation notifies: level is "" when only the
	// mute was asked for, and mutes whether that was.
	Notify(ch, level string, muted, mutes bool) error
	// Unread is told the first message the viewer wants unread again.
	Unread(ch, ts string) error
	Leave(ch string) error
	Invite(ch string, users []string) error
	Kick(ch, user string) error
	Rename(ch, name string) error
}

func (w *World) settings() Settings {
	if w.custom == nil || w.custom.ReadOnly {
		return nil
	}
	s, _ := w.custom.Remote.(Settings)
	return s
}

// settingsDo are the writes Settings has a method for.
func settingsDo(method string) bool {
	switch method {
	case "users.setPresence", "users.profile.set", "conversations.leave", "conversations.invite", "conversations.kick", "conversations.rename":
		return true
	}
	return false
}

// selfAPI answers the methods Settings is about.
func (w *World) selfAPI(method string, f url.Values) (out any, handled bool) {
	s := w.settings()
	refused := func() (any, bool) { return failMap("restricted_action"), true }
	ch := f.Get("channel")
	switch method {
	case "users.getPresence":
		if u := f.Get("user"); u != "" && u != SelfID {
			return nil, false
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		p := "away"
		if u := w.users[SelfID]; u != nil && u.Presence == "active" && !w.away {
			p = "active"
		}
		return okMap("presence", p, "online", p == "active", "manual_away", w.away), true
	case "dnd.info":
		if u := f.Get("user"); u != "" && u != SelfID {
			return nil, false
		}
		st := w.snoozeStatus()
		st["ok"] = true
		return st, true
	case "dnd.setSnooze", "dnd.endSnooze":
		var until time.Time
		if method == "dnd.setSnooze" {
			n, err := strconv.Atoi(f.Get("num_minutes"))
			if err != nil || n <= 0 {
				return failMap("missing_duration"), true
			}
			until = time.Now().Add(time.Duration(n) * time.Minute)
		}
		if s != nil && s.Snooze(until) != nil {
			return refused()
		}
		w.pausedByHand(until)
		st := w.snoozeStatus()
		st["ok"] = true
		return st, true
	case "dnd.endDnd": // the schedule's pause, this time
		if from, to, ok := w.quietHours(time.Now()); ok && !from.After(time.Now()) {
			w.fs.SetPrefs(map[string]any{quietOver: int(to.Unix())})
		}
		w.tellQuiet()
		st := w.snoozeStatus()
		st["ok"] = true
		return st, true
	case "users.prefs.set":
		if f.Get("name") == focusPref && !w.focusMode(s, f) {
			return refused()
		}
		time.AfterFunc(100*time.Millisecond, w.tellQuiet) // once it is stored
		return nil, false
	case "users.prefs.setNotifications":
		w.keywordsAsked(f)
		if s == nil || f.Get("global") == "true" {
			return nil, false
		}
		mute, mutes := notifyPref(f, "muted")
		level, levels := notifyPref(f, "desktop")
		if !mutes && !levels {
			return nil, false
		}
		for _, id := range strings.Split(orStr(f.Get("channel_ids"), f.Get("channel_id")), ",") {
			if id == "" {
				continue
			}
			on := mute == "true"
			if !mutes {
				on = w.Muted(id)
			}
			if s.Notify(id, level, on, mutes) != nil {
				return refused()
			}
		}
		return nil, false // the fake server keeps the setting
	case "conversations.mark":
		if s == nil {
			return nil, false
		}
		if first := w.unreadAgain(ch, f.Get("ts"), f.Get("tack_unread") == "1"); first != "" {
			if s.Unread(ch, first) != nil {
				return refused()
			}
			return w.mark(ch, f.Get("ts")), true
		}
	}
	if s == nil {
		switch { // a made-up organization
		case method == "conversations.invite":
			return w.people(ch, func(ids []string) []string { return with(ids, strings.Split(f.Get("users"), ",")) }), true
		case method == "conversations.kick" && strings.HasPrefix(ch, "C"):
			return w.people(ch, func(ids []string) []string {
				return slices.DeleteFunc(ids, func(id string) bool { return id == f.Get("user") })
			}), true
		}
		return nil, false
	}
	switch method {
	case "users.setPresence":
		away := f.Get("presence") == "away"
		if s.Away(away) != nil {
			return refused()
		}
		w.mu.Lock()
		w.away = away
		w.mu.Unlock()
		w.setPresence(SelfID, map[bool]string{true: "away", false: "active"}[away])
		return okMap(), true
	case "users.profile.set":
		var p map[string]any
		if json.Unmarshal([]byte(f.Get("profile")), &p) != nil || len(p) == 0 {
			return failMap("invalid_profile"), true
		}
		for k, v := range p {
			if k == "ooo_message" && v == "" { // no automatic reply to clear
				continue
			}
			if !strings.HasPrefix(k, "status_") { // the rest is the company's to change
				return refused()
			}
		}
		text, _ := p["status_text"].(string)
		emoji, _ := p["status_emoji"].(string)
		var until time.Time
		if v, _ := p["status_expiration"].(float64); v > 0 {
			until = time.Unix(int64(v), 0)
		}
		out, err := w.statusByHand(s, f, text, emoji, until)
		if err != nil {
			return refused()
		}
		return out, true
	case "conversations.leave":
		if s.Leave(ch) != nil {
			return refused()
		}
		w.mu.Lock()
		if c, ok := w.convLocked(ch); ok {
			c.IsOpen = false
		}
		w.mu.Unlock()
		return w.leave(ch), true
	case "conversations.invite", "conversations.kick":
		users := strings.FieldsFunc(orStr(f.Get("users"), f.Get("user")), func(r rune) bool { return r == ',' || r == ' ' })
		if len(users) == 0 {
			return failMap("no_user"), true
		}
		if method == "conversations.kick" {
			if err := s.Kick(ch, users[0]); err != nil {
				return refusedFor(err), true
			}
		} else if strings.HasPrefix(ch, "C") && f.Get("whole_team") != "true" && !w.private(ch) { // nobody was told what it means
			return refused()
		} else if err := s.Invite(ch, users); err != nil {
			no := refusedFor(err)
			var r *Refusal
			if errors.As(err, &r) && len(r.Failed) > 0 { // the others are in
				users = slices.DeleteFunc(users, func(id string) bool { return slices.Contains(r.Failed, id) })
				w.people(ch, func(ids []string) []string { return with(ids, users) })
			}
			return no, true
		}
		return w.people(ch, func(ids []string) []string {
			if method == "conversations.kick" {
				return slices.DeleteFunc(ids, func(id string) bool { return id == users[0] })
			}
			return with(ids, users)
		}), true
	case "conversations.rename":
		name := strings.TrimSpace(f.Get("name"))
		if name == "" {
			return failMap("invalid_name_required"), true
		}
		if s.Rename(ch, name) != nil {
			return refused()
		}
		return w.Rename(ch, name), true
	}
	return nil, false
}

// What of a channel notifies, as the client says it.
const (
	NotifyAll      = "everything"
	NotifyMentions = "mentions_dms"
	NotifyNothing  = "nothing"
)

func notifyPref(f url.Values, name string) (value string, asked bool) {
	if f.Get("name") == name {
		return f.Get("value"), true
	}
	var ps []struct{ Name, Value string }
	_ = json.Unmarshal([]byte(f.Get("prefs")), &ps)
	for _, p := range ps {
		if p.Name == name {
			return p.Value, true
		}
	}
	return "", false
}

func (w *World) snoozeStatus() map[string]any {
	from, to, quiet := w.quietHours(time.Now())
	focus := w.focusEnds()
	w.mu.Lock()
	defer w.mu.Unlock()
	st := map[string]any{"dnd_enabled": false, "next_dnd_start_ts": 1, "next_dnd_end_ts": 1, "snooze_enabled": false}
	if quiet {
		st["dnd_enabled"], st["next_dnd_start_ts"], st["next_dnd_end_ts"] = true, from.Unix(), to.Unix()
	}
	w.quietTold = [2]int64{from.Unix(), to.Unix()}
	if left := time.Until(w.snooze); left > 0 {
		st["snooze_enabled"], st["snooze_endtime"], st["snooze_remaining"] = true, w.snooze.Unix(), int(left.Seconds())
		if focus > 0 {
			st["dnd_profile_status"] = map[string]any{"type": "focus_mode", "text": "", "emoji": ""}
		}
		if focus == focusForever {
			st["snooze_endtime"] = int64(focusForever)
		}
	}
	return st
}

// quietHours is the pause the schedule in the preferences makes at now, or the
// one that comes next; ok is whether there is a schedule.
func (w *World) quietHours(now time.Time) (from, to time.Time, ok bool) {
	prefs := w.fs.Prefs()
	p := quietPrefs(func(name string) string {
		if v := prefs[name]; v != nil {
			return fmt.Sprint(v)
		}
		return ""
	})
	from, to, ok = p.quiet(now)
	if ok && !from.After(now) && w.endsAt(quietOver) == to.Unix() {
		return p.quiet(to)
	}
	return from, to, ok
}

// tellQuiet tells the client when the pause its schedule makes isn't the one
// it knows: the schedule changed, or the last one ended.
func (w *World) tellQuiet() {
	w.mu.Lock()
	told := w.quietTold
	w.mu.Unlock()
	st := w.snoozeStatus()
	w.mu.Lock()
	same := w.quietTold == told
	w.mu.Unlock()
	if !same {
		w.fs.Push(map[string]any{"type": "dnd_updated", "user": SelfID, "dnd_status": st})
	}
}

// unreadAgain is the first message after ts when a mark at ts would move
// the read cursor back, or leaves them unread on purpose: they may have been
// read elsewhere. "" when it only reads.
func (w *World) unreadAgain(ch, ts string, left bool) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !left && !tsBefore(ts, w.lastRead[ch]) {
		return ""
	}
	first := ""
	for _, m := range w.hist[ch] {
		if tsBefore(ts, m.TS) && (first == "" || tsBefore(m.TS, first)) {
			first = m.TS
		}
	}
	return first
}

// MarkTo moves ch's read cursor to ts, further on or back: where the viewer left it on
// another device.
func (w *World) MarkTo(ch, ts string) {
	w.mu.Lock()
	same := ts == w.lastRead[ch]
	w.mu.Unlock()
	if !same {
		w.mark(ch, ts)
	}
}

// with is ids and those of more that aren't among them.
func with(ids, more []string) []string {
	for _, u := range more {
		if !slices.Contains(ids, u) {
			ids = append(ids, u)
		}
	}
	return ids
}

func (w *World) private(ch string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	c, ok := w.convLocked(ch)
	return ok && c.IsPrivate
}

func (w *World) people(ch string, change func([]string) []string) any {
	w.mu.Lock()
	defer w.mu.Unlock()
	c, ok := w.convLocked(ch)
	if !ok {
		return failMap("channel_not_found")
	}
	if strings.HasPrefix(ch, "C") && len(c.Members) == 0 {
		return okMap("channel", w.convOutLocked(*c)) // its people weren't read yet
	}
	c.Members = change(slices.Clone(w.membersLocked(c)))
	c.NumMembers = len(c.Members)
	return okMap("channel", w.convOutLocked(*c))
}

// Rename gives a group chat a name.
func (w *World) Rename(ch, name string) any {
	w.mu.Lock()
	defer w.mu.Unlock()
	c, ok := w.convLocked(ch)
	if !ok {
		return failMap("channel_not_found")
	}
	if c.Name = name; c.IsMPIM {
		c.Properties = json.RawMessage(`{"has_custom_mpdm_name":true}`)
	}
	return okMap("channel", w.convOutLocked(*c))
}

// SetMuted tells the client a conversation was muted on another device.
func (w *World) SetMuted(ch string, on bool) { w.fs.SetMuted(ch, on) }

// SetNotifyLevel is SetMuted for what of ch notifies.
func (w *World) SetNotifyLevel(ch, level string) { w.fs.SetNotify(ch, "desktop", level) }

// NotifyLevel is what of ch notifies here; "" when it was never set.
func (w *World) NotifyLevel(ch string) string {
	level, _ := w.fs.ChannelNotify(ch)["desktop"].(string)
	return level
}

// Muted reports whether ch is muted here.
func (w *World) Muted(ch string) bool {
	on, _ := w.fs.ChannelNotify(ch)["muted"].(bool)
	return on
}

// Stand is the viewer being away, or not to be disturbed until quiet, as the
// service has it: chosen here or on another device.
func (w *World) Stand(away bool, quiet time.Time) {
	ours := time.Until(quiet) <= 0 && w.FocusIsAlong()
	if ours { // their own pause is over, and the calendar's goes on
		w.goesUnder(time.Time{})
		quiet = focusPause(w.focusEnds())
		w.mu.Lock()
		if time.Until(w.snooze) > 0 && w.snooze.Sub(quiet).Abs() < time.Minute {
			quiet = w.snooze // no news
		}
		w.mu.Unlock()
	}
	w.mu.Lock()
	moved, paused := w.away != away, !w.snooze.Equal(quiet)
	w.away, w.snooze = away, quiet
	w.mu.Unlock()
	if moved {
		w.fs.Push(map[string]any{"type": "manual_presence_change", "presence": map[bool]string{true: "away", false: "active"}[away]})
		w.setPresence(SelfID, map[bool]string{true: "away", false: "active"}[away])
	}
	switch {
	case !paused:
	case time.Until(quiet) <= 0:
		w.FocusOver(time.Time{})
	case !ours:
		w.toldOfPause(quiet)
	}
	if paused {
		w.fs.Push(map[string]any{"type": "dnd_updated", "user": SelfID, "dnd_status": w.snoozeStatus()})
	}
}
