package teams

import (
	"strconv"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/fakeslack"
	"github.com/some-du6e/clack/internal/slack"
)

// A word the viewer asked to be told of is a mention: in the channel's number and in
// Activity, when the message comes and when it is loaded. Teams knows nothing of it.
func TestKeywordsCallYou(t *testing.T) {
	b, _, call := serveRemoteAs(t, true)
	w := b.sess.World
	ch, dm, ana := b.byConv["19:t@thread.tacv2"], b.byConv[chatID], b.userID("8:orgid:ana")
	now := time.Now().Add(-time.Hour).Unix()
	at := func(n int64) string { return strconv.FormatInt(now+n, 10) + ".000000" }
	w.SetRead(ch, at(0))
	w.SetRead(dm, at(0))
	say := func(conv string, n int64, m slack.Message) {
		m.TS, m.User = at(n), ana
		w.Receive(conv, m)
	}
	counted := func(call func(string, ...string) map[string]any) (mentions, activity, unread int) {
		for _, c := range call("client.counts")["channels"].([]any) {
			if c := c.(map[string]any); c["id"] == ch {
				n, _ := c["mention_count"].(float64)
				mentions = int(n)
			}
		}
		for _, x := range call("activity.feed", "limit", "50")["items"].([]any) {
			x := x.(map[string]any)
			if x["item"].(map[string]any)["type"] == "keyword" {
				activity++
				if x["is_unread"] == true {
					unread++
				}
			}
		}
		return
	}
	check := func(when string, call func(string, ...string) map[string]any, want ...int) {
		t.Helper()
		m, a, u := counted(call)
		if m != want[0] || a != want[1] || u != want[2] {
			t.Errorf("%s: %d in the channel's number, %d in Activity with %d unread; want %v", when, m, a, u, want)
		}
	}

	say(ch, 1, slack.Message{Text: "o frete subiu"})
	check("before there are keywords", call, 0, 0, 0)
	if r := call("users.prefs.setNotifications", "global", "true", "name", "global_keywords", "value", "Frete, nota fiscal,"); r["ok"] != true {
		t.Fatal(r)
	}
	say(ch, 2, slack.Message{Text: "o FRETE de novo"})
	say(ch, 3, slack.Message{Text: "fretes são outra palavra"})
	say(ch, 4, slack.Message{Text: "frete", BotID: "B1"})
	say(dm, 5, slack.Message{Text: "frete, só para você"})
	check("as they come", call, 2, 1, 1) // the first too: it is unread and says it
	say(ch, 6, slack.Message{Text: "a nota fiscal saiu <@" + call("auth.test")["user_id"].(string) + ">"})
	check("one that calls them by name as well", call, 3, 1, 1)
	call("conversations.mark", "channel", ch, "ts", at(6))
	check("read", call, 0, 1, 0)

	// what is loaded, at the next start
	saved, err := w.State("me")
	if err != nil {
		t.Fatal(err)
	}
	next, _, call2 := serveRemoteAs(t, true)
	post := func(n int64, text string) slack.Message { return slack.Message{TS: at(n), User: ana, Text: text} }
	old := slack.Message{TS: strconv.FormatInt(time.Now().AddDate(0, -2, 0).Unix(), 10) + ".000000", User: ana, Text: "frete antigo"}
	next.sess.World.Merge(ch, []slack.Message{old, post(2, "o FRETE de novo")}, nil)
	next.sess.World.SetRead(ch, at(6))
	if err := next.sess.World.Restore(saved); err != nil {
		t.Fatal(err)
	}
	check("the next start", call2, 0, 1, 0)
	next.sess.World.Merge(ch, []slack.Message{post(7, "mais um frete"), post(8, "nada")}, nil)
	check("one that came while Tack was closed", call2, 1, 2, 1)
}

// A group of theirs calls them too, and goes on counting when the numbers are read again.
func TestGroupMentionIsCounted(t *testing.T) {
	b, _, call := serveRemoteAs(t, true)
	w := b.sess.World
	ch, ana := b.byConv["19:t@thread.tacv2"], b.userID("8:orgid:ana")
	now := time.Now().Add(-time.Hour).Unix()
	at := func(n int64) string { return strconv.FormatInt(now+n, 10) + ".000000" }
	group := func(id string, who ...string) fakeslack.UsergroupFixture {
		return fakeslack.UsergroupFixture{Group: slack.Usergroup{ID: id, Handle: id}, Members: who}
	}
	w.SetUsergroups([]fakeslack.UsergroupFixture{group("SMINE", demo.SelfID, ana), group("SOTHER", ana)})
	w.SetRead(ch, at(0))
	w.Receive(ch, slack.Message{TS: at(1), User: ana, Text: "<!subteam^SMINE> podem olhar?"})
	w.Receive(ch, slack.Message{TS: at(2), User: ana, Text: "<!subteam^SOTHER> e vocês?"})
	for _, c := range call("client.counts")["channels"].([]any) {
		if c := c.(map[string]any); c["id"] == ch && c["mention_count"] != 1.0 {
			t.Errorf("the channel counts %v mentions, want the one of their group", c["mention_count"])
		}
	}
}
