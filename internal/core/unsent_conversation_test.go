package core

import (
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/slack"
)

// A message sent where nobody has looked yet (from a notification, from a
// list) that fails is told of, and is there once somebody looks: in the
// conversation, or in the thread it was written in. Sent again, it is once.
func TestUnsentWaitsInItsConversation(t *testing.T) {
	fs, a := bootFake(t)
	ctx := t.Context()
	ch, root := "", ""
	for _, id := range a.S.ConvIDs() {
		page, err := a.C.History(ctx, id, slack.HistoryOpts{Limit: 50})
		if err != nil || a.S.Timeline(id) != nil {
			continue
		}
		if i := slices.IndexFunc(page.Messages, func(m slack.Message) bool { return m.ReplyCount > 0 && m.ThreadTS == m.TS }); i >= 0 {
			ch, root = id, page.Messages[i].TS
			break
		}
	}
	if ch == "" {
		t.Fatal("no conversation with a thread")
	}
	events, stop := a.Subscribe()
	defer stop()
	fs.SetHook(answering("chat.postMessage", func(url.Values) (any, bool) { return map[string]any{"ok": false, "error": "cannot_post"}, true }))
	send := func(text, thread string) string {
		t.Helper()
		if _, err := a.Send(ctx, SendOpts{Channel: ch, ThreadTS: thread, Text: text}); err == nil {
			t.Fatal("it went")
		}
		for late := time.After(5 * time.Second); ; {
			select {
			case ev := <-events:
				if ev.Type != "send_failed" {
					continue
				}
				if ev.Channel != ch || ev.ThreadTS != thread || ev.Msg == nil || ev.Msg.Text != text || !ev.Msg.Failed {
					t.Errorf("told of %+v", ev)
				}
				return ev.ClientMsgID
			case <-late:
				t.Fatal("nobody is told")
			}
		}
	}
	cid := send("não foi", "")
	send("nem a resposta", root)
	count := func(ms []slack.Message, text string) (n int) {
		for _, m := range ms {
			if m.Text == text {
				n++
			}
		}
		return n
	}
	if err := a.fetchLatest(ctx, ch); err != nil {
		t.Fatal(err)
	}
	if n := count(a.S.Timeline(ch).Msgs, "não foi"); n != 1 {
		t.Errorf("%d of it in the conversation", n)
	}
	if n := count(a.S.Timeline(ch).Msgs, "nem a resposta"); n != 0 {
		t.Error("the reply is in the conversation")
	}
	if _, err := a.Replies(ctx, ch, root); err != nil {
		t.Fatal(err)
	}
	if th, _ := a.S.Thread(ch, root); count(th, "nem a resposta") != 1 || count(th, "não foi") != 0 {
		t.Errorf("the thread has %d of the reply, %d of the message", count(th, "nem a resposta"), count(th, "não foi"))
	}

	// where it can only be read, the one who wrote is told there alone
	fs.SetHook(answering("chat.postMessage", func(url.Values) (any, bool) {
		return map[string]any{"ok": false, "error": "restricted_action_read_only_channel"}, true
	}))
	_, _ = a.Send(ctx, SendOpts{Channel: ch, Text: "aqui não"})
	fs.SetHook(nil)
	if _, err := a.Resend(ctx, ch, cid); err != nil {
		t.Fatal(err)
	}
	for late := time.After(time.Second); ; {
		select {
		case ev := <-events:
			if ev.Type == "send_failed" {
				t.Errorf("told of %+v", ev)
			}
			continue
		case <-late:
		}
		break
	}
	if err := a.fetchLatest(ctx, ch); err != nil {
		t.Fatal(err)
	}
	if n := count(a.S.Timeline(ch).Msgs, "não foi"); n != 1 {
		t.Errorf("sent again, %d of it", n)
	}
}
