package teams

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/store"
)

// A thread seen is read: the count goes, and stays gone at the next start.
func TestThreadsAreReadOnce(t *testing.T) {
	b, _, call := serveRemoteAs(t, true)
	w := b.sess.World
	ch := b.byConv["19:t@thread.tacv2"]
	call("conversations.history", "channel", ch)
	const root = "1700000004.000000"
	ana := b.userID("8:orgid:ana")
	c, err := b.Session().NewClient()
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(t.TempDir())
	svc := core.New(c, st)
	t.Cleanup(svc.Shutdown)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := svc.Boot(ctx); err != nil {
		t.Fatal(err)
	}
	svc.SetRealtime(true)
	eventually(t, "no socket", func() bool { return b.Session().FS.Sockets() > 0 })
	state := func(unread bool, mentions int, when string) {
		t.Helper()
		eventually(t, when, func() bool { s := svc.ThreadsState(); return s.Unread == unread && s.Mentions == mentions })
		threads := call("client.counts")["threads"].(map[string]any)
		if threads["has_unreads"] != unread || int(threads["mention_count"].(float64)) != mentions {
			t.Errorf("%s: counts %v", when, threads)
		}
	}
	reply := func(user, ts, text string) {
		w.Receive(ch, slack.Message{Type: "message", TS: ts, ThreadTS: root, User: user, Text: text})
	}
	at := func(s int) string { return microOf(time.Now().Add(time.Duration(s) * time.Second)) }

	state(false, 0, "a thread the viewer isn't in counted")
	first, second := at(-20), at(-10)
	reply(ana, first, "<@U0SELF0001> pode ver?")
	reply(ana, second, "<@U0SELF0001> e isto?")
	state(true, 2, "two mentions in a thread")

	page, err := svc.Threads(ctx, "", 10)
	if err != nil || len(page.Threads) != 1 || page.Threads[0].UnreadCount != 2 {
		t.Fatalf("threads: %v %+v", err, page.Threads)
	}
	// what the page needs to mark by itself what it shows
	if sub := st.ThreadSubOf(ch, &slack.Message{TS: root}); !sub.Subscribed || sub.LastRead == "" || !(sub.LastRead < first) {
		t.Fatalf("subscription %+v", sub)
	}
	if err := svc.MarkThread(ctx, ch, root, second); err != nil {
		t.Fatal(err)
	}
	state(false, 0, "still counted after it was read")

	saved, err := w.State("me")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.MarkThreadUnread(ctx, ch, root, second); err != nil {
		t.Fatal(err)
	}
	state(true, 1, "marked unread from the last reply")

	if err := w.Restore(saved); err != nil {
		t.Fatal(err)
	}
	if n := call("client.counts")["threads"].(map[string]any); n["has_unreads"] != false {
		t.Errorf("the next start counts it again: %v", n)
	}

	// answering, here or in Teams, reads what came before
	reply(ana, at(1), "<@U0SELF0001> e agora?")
	state(true, 1, "a new mention")
	reply("U0SELF0001", at(2), "feito")
	reply(ana, at(3), "obrigada")
	state(true, 0, "an answer after the viewer's own")
	if err := svc.SubscribeThread(ctx, ch, root, false); err != nil {
		t.Fatal(err)
	}
	state(false, 0, "no longer followed")
	reply(ana, at(4), "mais uma")
	state(false, 0, "news of a thread left")
	if err := svc.SubscribeThread(ctx, ch, root, true); err != nil {
		t.Fatal(err)
	}
	reply(ana, at(5), "voltou")
	state(true, 0, "followed again")
}

func microOf(t time.Time) string { ts, _ := slackTS(strconv.FormatInt(t.UnixMilli(), 10)); return ts }

// The number on the Activity tab is of what its list shows unread: one read in
// Teams isn't in either, though it is in a thread nobody opened here.
func TestActivityNumberIsTheLists(t *testing.T) {
	b, _, call := serveRemoteAs(t, true)
	w := b.sess.World
	ch, dm := b.byConv["19:t@thread.tacv2"], b.byConv[chatID]
	call("conversations.history", "channel", ch)
	call("conversations.history", "channel", dm)
	ana := b.userID("8:orgid:ana")
	c, err := b.Session().NewClient()
	if err != nil {
		t.Fatal(err)
	}
	svc := core.New(c, store.New(t.TempDir()))
	t.Cleanup(svc.Shutdown)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := svc.Boot(ctx); err != nil {
		t.Fatal(err)
	}
	svc.SetRealtime(true)
	eventually(t, "no socket", func() bool { return b.Session().FS.Sockets() > 0 })
	agree := func(want int, when string) {
		t.Helper()
		listed := 0
		for _, x := range call("activity.feed", "limit", "50", "types", "at_user,at_channel,at_user_group")["items"].([]any) {
			if x.(map[string]any)["is_unread"] == true {
				listed++
			}
		}
		if listed != want {
			t.Errorf("%s: %d unread in the list, want %d", when, listed, want)
		}
		eventually(t, when+": the tab doesn't say the same", func() bool { return svc.ActivityBadgeCount() == want })
	}
	at := func(s int) string { return microOf(time.Now().Add(time.Duration(s) * time.Second)) }
	const root = "1700000004.000000"
	say := func(ts, thread, text string) {
		w.Receive(ch, slack.Message{Type: "message", TS: ts, ThreadTS: thread, User: ana, Text: text})
	}
	agree(0, "at first")
	inThread, inChannel, more := at(-30), at(-20), at(-10)
	say(inThread, root, "<@U0SELF0001> pode ver?")
	say(inChannel, "", "<@U0SELF0001> e aqui?")
	agree(2, "a mention in a thread and one in the channel")
	w.AddActivity("at_user", ch, inThread, root, ana, "", "17", false) // read in Teams
	w.TellBadges()
	agree(1, "the first was read in Teams")
	if s := svc.ThreadsState(); s.Mentions != 0 {
		t.Errorf("Threads still tells of it: %+v", s)
	}
	call("conversations.mark", "channel", ch, "ts", inChannel)
	agree(0, "the channel was read")
	say(more, root, "<@U0SELF0001> e agora?")
	agree(1, "a new one")
	call("activity.markAllRead")
	agree(0, "all marked read in Activity")
	gone := at(-7)
	say(gone, "", "<@U0SELF0001> ops")
	agree(1, "one more")
	w.Remove(ch, gone)
	agree(0, "it was deleted")
	// what doesn't count doesn't go either
	w.Receive(dm, slack.Message{Type: "message", TS: at(-5), User: ana, Text: "oi"})
	agree(0, "a DM")
	unread := 0
	for _, x := range call("activity.feed", "limit", "50")["items"].([]any) {
		if x.(map[string]any)["is_unread"] == true {
			unread++
		}
	}
	if unread != 1 {
		t.Errorf("%d unread items, want the DM", unread)
	}
}
