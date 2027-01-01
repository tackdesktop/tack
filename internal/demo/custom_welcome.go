package demo

import (
	"encoding/json"
	"net/url"
)

// The card Slack shows over the message field of a channel just joined: which section it goes
// in, and what of it notifies. Slack's server says for which channels (its "megaphone"), and
// here it is the ones joined since Tack was opened, until the viewer closes it.

const (
	welcomeSpace = "message_input"
	welcomeCard  = "education_channel_join_banner"
)

// welcome has the card shown in ch, which the viewer has joined.
func (w *World) welcome(ch string) {
	w.mu.Lock()
	if w.joined == nil {
		w.joined = map[string]bool{}
	}
	w.joined[ch] = true
	w.mu.Unlock()
	w.fs.Push(map[string]any{"type": "megaphone_delayed_notification_ready", "space": welcomeSpace, "notification_name": welcomeCard, "notification_data": map[string]any{}})
}

// unwelcome takes the card away: the viewer closed it, or left.
func (w *World) unwelcome(ch string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.joined, ch)
}

// megaphones answers megaphone.notifications.list: of all Slack announces there, the card
// alone. With no channel it is whether any has it.
func (w *World) megaphones(f url.Values) map[string]any {
	var e struct {
		Spaces []string `json:"spaces"`
	}
	_ = json.Unmarshal([]byte(f.Get("event")), &e)
	out := map[string]any{}
	ch := f.Get("channel_id")
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, s := range e.Spaces {
		if out[s] = nil; s == welcomeSpace && (w.joined[ch] || ch == "" && len(w.joined) > 0) {
			out[s] = map[string]any{"name": welcomeCard, "data": map[string]any{}}
		}
	}
	return out
}
