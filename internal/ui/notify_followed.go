package ui

import (
	"encoding/json"

	"github.com/some-du6e/clack/internal/core"
)

// An answer in a thread the viewer follows, where the service isn't Slack. Slack's server
// decides on it before it sends its desktop_notification (nothing to somebody who turned
// those off, muted the channel or paused notifications) and writes its text. Here the
// workspace only says that the answer came.

// followedReply is the event of the answer a desktop_notification tells of.
func (b *backend) followedReply(ch, ts, thread, user string, text *string, c *convInfo) core.Event {
	m, ok := b.core.HeldMessage(ch, ts)
	if !ok {
		m = core.Message{TS: ts, Channel: ch, User: user, ThreadTS: thread}
		if text != nil {
			m.Text = *text
		}
	}
	return core.Event{Type: "message", Channel: ch, TS: ts, UserID: m.User, ConvKind: c.Kind, Msg: &m, Reply: true}
}

// followedReason is why the answer ev notifies nobody, as Slack's server would have it.
func (b *backend) followedReason(ev core.Event, c *convInfo) noteSkip {
	switch {
	case !b.core.GlobalNotifyBool("threads_everything", true):
		return noteSkipReply
	case ev.Msg.User != "" && ev.Msg.User == b.selfID:
		return noteSkipOwn
	case c.Muted:
		return noteSkipMuted
	case b.noteDNDHolds(ev, c, false):
		return noteSkipDND
	}
	return noteShow
}

// withContent is a desktop_notification with text as what it says.
func withContent(raw json.RawMessage, text string) json.RawMessage {
	e := map[string]any{}
	if json.Unmarshal(raw, &e) != nil {
		return raw
	}
	e["content"] = text
	out, err := json.Marshal(e)
	if err != nil {
		return raw
	}
	return out
}
