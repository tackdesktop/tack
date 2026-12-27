package teams

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// What was read, in Teams or here, isn't news again.
func TestActivityStaysRead(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	w := b.sess.World
	ch, dm := b.byConv["19:t@thread.tacv2"], b.byConv[chatID]
	call("conversations.history", "channel", ch)
	call("conversations.history", "channel", dm)
	item := func(id, kind, conv, msg, root, read string) string {
		return fmt.Sprintf(`{"id":%q,"version":%q,"messagetype":"Text","from":"8:orgid:ana","properties":{"isread":%q,"activity":"{\"activityType\":\"%s\",\"activitySubtype\":\"heart\",\"sourceThreadId\":\"%s\",\"sourceMessageId\":%s,\"sourceReplyChainId\":%s,\"sourceUserId\":\"8:orgid:ana\"}"}}`, id, id, read, kind, conv, msg, root)
	}
	feed := func(bookmark string) {
		p.set("48:notifications?", `{"properties":{"consumptionHorizonBookmark":"0;`+bookmark+`;0"}}`)
		p.set("48:notifications/messages?", `{"messages":[`+strings.Join([]string{
			item("1700000090003", "reactionInChat", chatID, "1700000002000", "0", "false"),
			item("1700000090002", "mention", "19:t@thread.tacv2", "1700000005000", "1700000004000", "false"),
			item("1700000090001", "reaction", "19:t@thread.tacv2", "1700000004000", "1700000004000", "false"),
		}, ",")+`]}`)
	}
	for _, id := range []string{"1700000090001", "1700000090002", "1700000090003"} {
		p.set("PUT 48:notifications/messages/"+id+"/properties?name=isread", `null`)
	}
	told := func() (ids []string) {
		p.mu.Lock()
		defer p.mu.Unlock()
		for _, a := range p.asked {
			if strings.HasPrefix(a, "PUT ") && strings.Contains(a, "48:notifications/messages/") {
				_, id, _ := strings.Cut(a, "/messages/")
				ids = append(ids, id[:13])
			}
		}
		return ids
	}
	unread := func() (n int) {
		for _, x := range call("activity.feed", "limit", "50")["items"].([]any) {
			if x.(map[string]any)["is_unread"] == true {
				n++
			}
		}
		return n
	}
	w.SetRead(ch, "1700000003.000000") // not read up to the mention

	feed("1700000090001") // Teams' "mark all as read", before the last two
	b.Catchup(context.Background())
	if n := unread(); n != 3 { // and the message in the DM
		t.Fatalf("%d unread, want the two after the bookmark and the DM: %v", n, call("activity.feed", "limit", "50")["items"])
	}
	// reading the thread reads the mention in it, there too
	call("subscriptions.thread.mark", "channel", ch, "thread_ts", "1700000004.000000", "ts", "1700000005.000000", "read", "1")
	if n := unread(); n != 2 {
		t.Errorf("%d unread after reading the thread", n)
	}
	eventually(t, "Teams wasn't told of the mention", func() bool { return len(told()) == 1 && told()[0] == "1700000090002" })
	call("activity.markAllRead")
	eventually(t, "Teams wasn't told of the rest", func() bool { return len(told()) == 2 })
	if n := unread(); n != 0 {
		t.Errorf("%d unread after marking all", n)
	}

	// the next start, with Teams' feed as it was
	saved, err := w.State("me")
	if err != nil {
		t.Fatal(err)
	}
	next, p2, call2 := serveRemoteAs(t, true)
	p, call = p2, call2
	call("conversations.history", "channel", ch)
	call("conversations.history", "channel", dm)
	if err := next.sess.World.Restore(saved); err != nil {
		t.Fatal(err)
	}
	feed("0")
	next.Catchup(context.Background())
	if n := unread(); n != 1 { // the reaction under the bookmark, which is gone here
		t.Errorf("%d unread at the next start", n)
	}
}

func TestFeedWrites(t *testing.T) {
	r := &Remote{write: true}
	const c = "https://teams.cloud.microsoft/api/chatsvc/br/v1/users/ME/conversations/48:notifications"
	for u, want := range map[string]bool{"/messages/17/properties?name=isread": true, "/messages/17/properties?name=emotions": false, "/messages": false, "/messages/17": false, "/properties?name=consumptionhorizon": false} {
		if got := r.allowedWrite("PUT", c+u); got != want {
			t.Errorf("%s: %v", u, got)
		}
	}
}
