package teams

import (
	"encoding/json"
	"testing"

	"github.com/some-du6e/clack/internal/demo"
)

func TestNotifyLevel(t *testing.T) {
	for _, c := range []struct {
		raw      string
		followed bool
		level    string
		replies  bool
	}{
		{`null`, false, demo.NotifyMentions, false},
		{`null`, true, demo.NotifyAll, true},
		{`"{\"allNewPosts\":\"On\",\"dskNotif\":\"On\",\"includeReplies\":true}"`, false, demo.NotifyAll, true},
		{`"{\"allNewPosts\":\"On\",\"includeReplies\":false}"`, true, demo.NotifyMentions, false},
		{`"{\"allNewPosts\":\"Off\"}"`, true, demo.NotifyNothing, false},
	} {
		level, replies := notifyLevel(json.RawMessage(c.raw), c.followed)
		if level != c.level || replies != c.replies {
			t.Errorf("%s (followed %v) is %s, %v", c.raw, c.followed, level, replies)
		}
		if back, _ := notifyLevel(json.RawMessage(levelValue(level, replies)), false); back != level {
			t.Errorf("%s comes back as %s", level, back)
		}
	}
}

func TestChannelLevels(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	ch, _ := b.idOf("19:t@thread.tacv2")
	w := b.sess.World
	last := func() string {
		b.umu.RLock()
		defer b.umu.RUnlock()
		return b.chans[ch].Notify
	}
	set := func(prefs string) {
		t.Helper()
		call("users.prefs.setNotifications", "global", "false", "channel_ids", ch, "prefs", prefs)
	}
	const write = "properties?name=" + channelLevel
	p.set("PUT conversations/19:t@thread.tacv2/"+write, "null")
	set(`[{"name":"desktop","value":"everything"},{"name":"muted","value":"false"}]`)
	if last() != demo.NotifyAll || p.count(write) != 1 {
		t.Fatalf("level %s after %d writes", last(), p.count(write))
	}
	set(`[{"name":"muted","value":"true"}]`)
	if last() != demo.NotifyNothing || !w.Muted(ch) {
		t.Errorf("muted: Teams has %s", last())
	}
	set(`[{"name":"muted","value":"false"}]`)
	if last() != demo.NotifyAll || w.Muted(ch) || p.count(write) != 3 {
		t.Errorf("unmuted: Teams has %s after %d writes", last(), p.count(write))
	}
	set(`[{"name":"desktop","value":"everything"}]`)
	if p.count(write) != 3 {
		t.Error("wrote a level that was already so")
	}

	// changed on another device
	b.umu.RLock()
	teams := append([]Team(nil), b.tenant.Teams...)
	b.umu.RUnlock()
	level := func(l string) {
		for i := range teams {
			teams[i].Channels = append([]Channel(nil), teams[i].Channels...)
			for j := range teams[i].Channels {
				if teams[i].Channels[j].ID == "19:t@thread.tacv2" {
					teams[i].Channels[j].Notify = l
				}
			}
		}
		b.applyTeams(teams)
	}
	level(demo.NotifyNothing)
	if w.NotifyLevel(ch) != demo.NotifyNothing || w.Muted(ch) {
		t.Errorf("turned off elsewhere, here %s", w.NotifyLevel(ch))
	}
	level(demo.NotifyAll)
	if w.NotifyLevel(ch) != demo.NotifyAll {
		t.Errorf("turned on elsewhere, here %s", w.NotifyLevel(ch))
	}
	if p.count(write) != 3 {
		t.Error("answered Teams' own change with a write")
	}
}
