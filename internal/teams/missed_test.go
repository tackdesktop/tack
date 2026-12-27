package teams

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// page writes messages from..to (newest first) as Teams answers them.
func pageOf(from, to int, older string) string {
	var ms []string
	for i := to; i >= from; i-- {
		ms = append(ms, fmt.Sprintf(`{"id":"17000001%05d","messagetype":"Text","content":"m%d","from":"8:orgid:ana","conversationLink":"https://x/conversations/%s"}`, i, i, chatID))
	}
	return `{"messages":[` + strings.Join(ms, ",") + `],"_metadata":{"backwardLink":"` + older + `"}}`
}

func stored(b *Bridge, ch string) (n int) {
	for _, m := range b.sess.World.Latest(ch, 500) {
		if strings.HasPrefix(m.Text, "m") {
			n++
		}
	}
	return n
}

// Everything that came while the connection was down is brought, and a
// failure on the way loses nothing: it is all asked for again.
func TestMissedMessages(t *testing.T) {
	b, p, call := serveRemote(t)
	ctx := context.Background()
	ch, _ := b.idOf(chatID)
	if err := b.poll(ctx, false); err != nil {
		t.Fatal(err)
	}
	call("conversations.history", "channel", ch, "limit", "50") // it is open
	b.mu.Lock()
	b.open = ""
	b.mu.Unlock()
	msgs := "conversations/" + chatID + "/messages"
	p.set(msgs, pageOf(41, 60, "https://other.example/x?syncState=two"))
	p.set("/v1/users/ME/conversations?", `{"conversations":[{"id":"`+chatID+`","lastMessage":{"id":"1700000100060","messagetype":"Text","content":"m60","from":"8:orgid:ana"}}]}`)
	p.set(msgs+"?syncState=two", `"not a page"`) // the second page doesn't come
	if err := b.poll(ctx, false); err == nil {
		t.Fatal("the failure went unseen")
	}
	p.set(msgs+"?syncState=two", pageOf(21, 40, "https://other.example/x?syncState=three"))
	p.set(msgs+"?syncState=three", pageOf(1, 20, "https://other.example/x?syncState=four"))
	p.set(msgs+"?syncState=four", `{"messages":[{"id":"1700000002000","messagetype":"Text","content":"oi","from":"8:orgid:ana"}],"_metadata":{"backwardLink":"https://other.example/x?syncState=five"}}`)
	for range 2 { // the second time there is nothing to do
		if err := b.poll(ctx, false); err != nil {
			t.Fatal(err)
		}
		if n := stored(b, ch); n != 60 {
			t.Fatalf("%d of the 60 missed messages came", n)
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	big := false
	for _, a := range p.asked {
		if strings.Contains(a, "syncState=five") {
			t.Error("read further back than what was known")
		}
		big = big || strings.Contains(a, "/messages?") && strings.HasSuffix(a, "pageSize=200")
	}
	if !big {
		t.Error("many missed messages were asked for in small pages")
	}
}

// A file that changes in a message already here changes here too.
func TestFilesChange(t *testing.T) {
	b, p, _ := serveRemote(t)
	ch, _ := b.idOf(chatID)
	msg := func(file string) string {
		return `{"messages":[{"id":"1700000002000","messagetype":"Text","content":"oi","from":"8:orgid:ana","properties":{"files":"[{\"id\":\"1\",\"fileName\":\"` + file + `\",\"objectUrl\":\"https://contoso.example/` + file + `\"}]"}}]}`
	}
	p.set("conversations/"+chatID+"/messages", msg("a.pdf"))
	if _, err := b.load(ch, false); err != nil {
		t.Fatal(err)
	}
	p.set("conversations/"+chatID+"/messages", msg("b.pdf"))
	if err := b.refresh(context.Background(), chatID); err != nil {
		t.Fatal(err)
	}
	m, _ := b.sess.World.Message(ch, "1700000002.000000")
	if len(m.Files) != 1 || m.Files[0].Name != "b.pdf" {
		t.Errorf("%+v", m.Files)
	}
}

// The same for what Teams announces: refresh doesn't take as seen what it
// couldn't store.
func TestRefreshFailureIsRetried(t *testing.T) {
	b, p, _ := serveRemote(t)
	ctx := context.Background()
	if err := b.poll(ctx, false); err != nil {
		t.Fatal(err)
	}
	ch, _ := b.idOf(chatID)
	msgs := "conversations/" + chatID + "/messages"
	p.mu.Lock()
	delete(p.answer, msgs)
	p.mu.Unlock()
	if err := b.refresh(ctx, chatID); err == nil {
		t.Fatal("the failure went unseen")
	}
	p.set(msgs, pageOf(1, 5, "https://other.example/x?syncState=two"))
	p.set(msgs+"?syncState=two", `{"messages":[{"id":"1700000002000","messagetype":"Text","content":"oi","from":"8:orgid:ana"}]}`)
	if err := b.refresh(ctx, chatID); err != nil {
		t.Fatal(err)
	}
	if n := stored(b, ch); n != 5 {
		t.Errorf("%d of 5 came", n)
	}
}

// A long thread is read to its beginning.
func TestLongThread(t *testing.T) {
	b, p, _ := serveRemote(t)
	ch, _ := b.idOf(teamID)
	link := `"from":"8:orgid:ana","messagetype":"Text","conversationLink":"https://x/conversations/` + teamID + `;messageid=1700000004000"`
	thread := "conversations/" + teamID + ";messageid=1700000004000/messages"
	p.set(thread, `{"messages":[{"id":"1700000007000","content":"nova",`+link+`},{"id":"1700000004000","content":"raiz",`+link+`}],"_metadata":{"backwardLink":"https://x/y?syncState=two"}}`)
	p.set(thread+"?syncState=two", `{"messages":[{"id":"1700000005500","content":"antiga",`+link+`}]}`)
	if err := b.loadThread(ch, "1700000004.000000"); err != nil {
		t.Fatal(err)
	}
	if n := len(b.sess.World.Thread(ch, "1700000004.000000")); n != 2 {
		t.Errorf("%d replies, want 2", n)
	}
}
