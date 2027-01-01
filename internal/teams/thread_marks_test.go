package teams

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/slack"
)

// A thread read, left unread or followed in Teams is so here, and the other way around.
func TestThreadMarks(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	w, ctx := b.sess.World, context.Background()
	ch := b.byConv["19:t@thread.tacv2"]
	call("conversations.history", "channel", ch)
	const root = "1700000004.000000"
	ana := b.userID("8:orgid:ana")
	id := func(ts string) string { return teamsID(ts) }
	at := func(s int) string {
		ts, _ := slackTS(fmt.Sprint(time.Now().Add(time.Duration(s) * time.Second).UnixMilli()))
		return ts
	}
	first, second := at(-20), at(-10)
	for _, ts := range []string{first, second} {
		w.Receive(ch, slack.Message{Type: "message", TS: ts, ThreadTS: root, User: ana, Text: "<@U0SELF0001> pode ver?"})
	}
	unread := func(want int, when string) {
		t.Helper()
		n := 0
		eventually(t, fmt.Sprintf("%s: not %d", when, want), func() bool {
			threads := call("client.counts")["threads"].(map[string]any)
			n = int(threads["mention_count"].(float64))
			return n == want && threads["has_unreads"] == (want > 0)
		})
	}
	followed := func(want bool, when string) { // the mentions are in Activity either way
		t.Helper()
		eventually(t, fmt.Sprintf("%s: not %v", when, want), func() bool {
			return call("client.counts")["threads"].(map[string]any)["has_unreads"] == want
		})
	}
	there := func(meta string) {
		t.Helper()
		p.set("POST /getrcmetadata", `{"rcMetadataList":[{"rootMessageId":`+id(root)+`,"rcMetadata":{`+meta+`}},{"rootMessageId":1,"rcMetadata":{"ch":5}}]}`)
		if err := b.threadsAsThere(ctx, time.Now(), false); err != nil {
			t.Fatal(err)
		}
	}
	told := func(what, want string) {
		t.Helper()
		eventually(t, what+": Teams isn't told "+want, func() bool { return p.lastOf("PUT", "/rcmetadata/"+id(root)) == want })
		eventually(t, what+": it doesn't end", func() bool {
			b.mu.Lock()
			defer b.mu.Unlock()
			return b.reads[ch+"/"+root].busy == 0
		})
		time.Sleep(time.Millisecond)
	}
	p.set("PUT /rcmetadata/"+id(root), "null")

	unread(2, "two mentions")
	there(`"lu":1`)
	unread(2, "Teams doesn't say")
	if got := p.lastOf("POST", "/getrcmetadata"); got != `{"rootMessageIds":[`+id(root)+`]}` {
		t.Errorf("it asks of %s", got)
	}
	there(`"ch":` + id(first))
	unread(1, "one read in Teams")
	there(`"ch":"` + id(root) + `"`)
	unread(1, "what was read stays read")
	there(`"ch":` + id(second))
	unread(0, "read in Teams")

	there(`"ch":` + id(second) + `,"chb":` + id(first) + `,"chbv":7`)
	unread(1, "left unread in Teams")
	call("subscriptions.thread.mark", "channel", ch, "thread_ts", root, "ts", second, "read", "1")
	unread(0, "read here")
	told("read here", `{"ch":`+id(second)+`,"chb":0}`)
	there(`"ch":` + id(second) + `,"chb":` + id(first) + `,"chbv":7`)
	unread(0, "the mark that was seen already")
	there(`"ch":` + id(second) + `,"chb":` + id(first) + `,"chbv":8`)
	unread(1, "left unread there once more")

	call("subscriptions.thread.mark", "channel", ch, "thread_ts", root, "ts", first, "read", "0")
	unread(2, "left unread here")
	var ms int64
	fmt.Sscan(id(first), &ms)
	told("left unread here", fmt.Sprintf(`{"chb":%d}`, ms-1))

	there(`"ch":1,"f":3`)
	followed(false, "not followed in Teams")
	there(`"ch":1,"f":1`)
	followed(true, "followed in Teams")
	call("subscriptions.thread.remove", "channel", ch, "thread_ts", root)
	followed(false, "not followed here")
	told("not followed here", `{"f":3}`)
	call("subscriptions.thread.add", "channel", ch, "thread_ts", root)
	told("followed here", `{"f":1}`)
	followed(true, "followed here")

	// what is asked while something is being told is from before it, or may be
	hold, in := make(chan struct{}), atomic.Bool{}
	p.mu.Lock()
	p.hook = func(method, u, _ string, _ bool) (int, string) {
		if method == "PUT" && strings.Contains(u, "/rcmetadata/") {
			in.Store(true)
			p.mu.Unlock()
			<-hold
			p.mu.Lock()
			return http.StatusOK, "null"
		}
		return 0, ""
	}
	p.mu.Unlock()
	call("subscriptions.thread.mark", "channel", ch, "thread_ts", root, "ts", second, "read", "1")
	eventually(t, "nothing is told", in.Load)
	there(`"chb":` + id(first) + `,"chbv":9`)
	unread(0, "read here, and Teams doesn't know yet")
	close(hold)
}

// A conversation that isn't a channel has no threads in Teams, and a bridge that only reads tells nothing.
func TestThreadMarksReadOnly(t *testing.T) {
	b, p, call := serveRemote(t)
	ch := b.byConv["19:t@thread.tacv2"]
	call("conversations.history", "channel", ch)
	call("subscriptions.thread.mark", "channel", ch, "thread_ts", "1700000004.000000", "ts", "1700000005.000000", "read", "1")
	dm, _ := b.idOf(chatID)
	b.ThreadRead(dm, "1700000004.000000", "1700000005.000000", false)
	time.Sleep(50 * time.Millisecond)
	if n := p.count("PUT /rcmetadata/"); n != 0 {
		t.Errorf("told %d times", n)
	}
	for u, want := range map[string]bool{
		"https://teams.microsoft.com/api/chatsvc/br/v1/users/ME/conversations/19%3At%40thread.tacv2/getrcmetadata":        true,
		"https://teams.microsoft.com/api/chatsvc/br/v1/users/ME/conversations/19%3At%40thread.tacv2/getrcmetadata?x=1":    false,
		"https://teams.microsoft.com/api/chatsvc/br/v1/users/ME/conversations/19%3At%40thread.tacv2/messages":             false,
		"https://teams.microsoft.com/api/chatsvc/br/v1/users/8:orgid:x/conversations/19%3At%40thread.tacv2/getrcmetadata": false,
	} {
		if got := allowed("POST", u); got != want {
			t.Errorf("POST %s: %v", u, got)
		}
	}
}

// A channel that refuses to say, one the viewer left, is asked again in an hour, and doesn't
// hold the others.
func TestThreadsOfAChannelThatRefuses(t *testing.T) {
	b, p, _ := serveRemoteAs(t, true)
	good, gone := b.byConv["19:t@thread.tacv2"], b.byConv["19:x@thread.tacv2"]
	b.setChannel(gone, func(c *channelInfo) { c.Hidden = false })
	for _, ch := range []string{good, gone} {
		root := b.sess.World.Receive(ch, slack.Message{User: b.userID("8:orgid:ana"), Text: "post"})
		b.sess.World.Receive(ch, slack.Message{User: b.userID("8:orgid:ana"), Text: "resposta", ThreadTS: root})
	}
	var all atomic.Bool
	p.mu.Lock()
	p.hook = func(_, u, _ string, _ bool) (int, string) {
		switch {
		case !strings.Contains(u, "/getrcmetadata"):
			return 0, ""
		case all.Load() || strings.Contains(u, "19:x@"):
			return http.StatusNotFound, "null"
		}
		return http.StatusOK, `{"rcMetadataList":[]}`
	}
	p.mu.Unlock()
	asked := func() [2]int {
		return [2]int{p.count("19:t@thread.tacv2/getrcmetadata"), p.count("19:x@thread.tacv2/getrcmetadata")}
	}
	begun := time.Now()
	look := func(after time.Duration) [2]int {
		b.lookAtThreads(context.Background(), begun.Add(after))
		eventually(t, "it doesn't end", func() bool {
			b.threads.mu.Lock()
			defer b.threads.mu.Unlock()
			return !b.threads.busy
		})
		return asked()
	}
	for _, x := range []struct {
		after time.Duration
		want  [2]int
	}{{0, [2]int{1, 1}}, {16 * time.Minute, [2]int{2, 1}}, {32 * time.Minute, [2]int{3, 1}}, {62 * time.Minute, [2]int{4, 2}}} {
		if got := look(x.after); got != x.want {
			t.Errorf("after %v, asked %v times, want %v", x.after, got, x.want)
		}
	}
	all.Store(true)
	for _, x := range []struct {
		after time.Duration
		want  [2]int
	}{{79 * time.Minute, [2]int{5, 2}}, {100 * time.Minute, [2]int{5, 2}}, {141 * time.Minute, [2]int{6, 3}}} {
		if got := look(x.after); got != x.want {
			t.Errorf("none says anything: after %v, asked %v times, want %v", x.after, got, x.want)
		}
	}
}

// Who reads a message as text gets a link's address where its text is the same with the
// middle left out.
func TestPlainTextOfACutAddress(t *testing.T) {
	long := "https://contoso.example/pasta/" + strings.Repeat("a", 150) + "/fim"
	for in, want := range map[string]string{
		"veja <" + long + "|" + long[:60] + "[…]" + long[len(long)-20:] + ">": "veja " + long,
		"veja <" + long + "|o guia>":              "veja o guia",
		"veja <" + long + "|a parte […] do guia>": "veja a parte […] do guia",
		"veja <" + long + ">":                     "veja " + long,
	} {
		if got := plainText(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
