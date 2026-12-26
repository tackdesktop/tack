package teams

import (
	"encoding/json"

	"github.com/some-du6e/clack/internal/demo"
)

// channelLevel is where Teams keeps what of a channel notifies: a banner and
// the activity feed, the feed alone, or nothing. The feed alone is what
// Slack calls mentions.
const channelLevel = "channelNotificationSettings"

type levelSettings struct {
	Posts   string `json:"allNewPosts"`
	Desktop string `json:"dskNotif,omitempty"`
	Replies bool   `json:"includeReplies"`
}

// notifyLevel reads a channel's setting: a JSON text, or nothing for one
// never changed, which follows whether the viewer follows the channel.
func notifyLevel(raw json.RawMessage, followed bool) (level string, replies bool) {
	var s levelSettings
	inner(raw, &s)
	switch {
	case s.Posts == "" && followed:
		return demo.NotifyAll, true
	case s.Posts == "":
		return demo.NotifyMentions, false
	case s.Posts != "On":
		return demo.NotifyNothing, s.Replies
	case s.Desktop == "On":
		return demo.NotifyAll, s.Replies
	}
	return demo.NotifyMentions, s.Replies
}

func levelValue(level string, replies bool) string {
	// silent keeps whether the replies were wanted, for when the sound is back
	s := levelSettings{Posts: "On", Replies: replies}
	switch level {
	case demo.NotifyAll:
		s.Desktop = "On"
	case demo.NotifyNothing:
		s.Posts = "Off"
	}
	raw, _ := json.Marshal(s)
	return string(raw)
}

func (b *Bridge) setLevel(ch, level string, muted bool) error {
	c, _, ok := b.channel(ch)
	if !ok {
		return nil
	}
	if level == "" {
		level = b.sess.World.NotifyLevel(ch)
	}
	switch {
	case muted:
		level = demo.NotifyNothing
	case level == "" || level == "default":
		level = demo.NotifyMentions
	case level != demo.NotifyAll && level != demo.NotifyMentions && level != demo.NotifyNothing:
		return logged(errNotAllowed)
	}
	if level == c.Notify {
		return nil
	}
	ctx, cancel := b.writing()
	defer cancel()
	if err := logged(b.remote.property(ctx, "avisos do canal", c.ID, channelLevel, levelValue(level, c.Replies))); err != nil {
		return err
	}
	b.setChannel(ch, func(c *channelInfo) { c.Notify = level })
	return nil
}

// leveled shows a level set on another device. A channel muted here is
// silent there, which is no news.
func (b *Bridge) leveled(ch, level string) {
	w := b.sess.World
	if w.Muted(ch) {
		if level == demo.NotifyNothing {
			return
		}
		w.SetMuted(ch, false)
	}
	w.SetNotifyLevel(ch, level)
}

// levels shows the levels Teams had when the app opened.
func (b *Bridge) levels() {
	b.umu.RLock()
	now := map[string]string{}
	for id, c := range b.chans {
		if !c.Hidden && c.Notify != "" && c.Notify != demo.NotifyMentions {
			now[id] = c.Notify
		}
	}
	b.umu.RUnlock()
	for id, level := range now {
		if w := b.sess.World; !w.Muted(id) && w.NotifyLevel(id) != level {
			b.leveled(id, level)
		}
	}
}
