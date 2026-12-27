package teams

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"
)

const generalConv = "19:t@thread.tacv2"

func threadLink(root string) string {
	return "https://x/conversations/" + generalConv + ";messageid=" + root
}

// A reply that mentions the viewer, in a thread whose post isn't loaded, is
// told like any other: with the post read first, it came in without a word.
func TestReplyInUnloadedThreadIsTold(t *testing.T) {
	for name, root := range map[string]string{
		"post on the page": `{"id":"1700000300000","messagetype":"RichText/Html","content":"<p>raiz</p>","from":"8:orgid:ana","conversationLink":"` + threadLink("1700000300000") + `"}`,
		"long thread":      ``,
	} {
		t.Run(name, func(t *testing.T) {
			b, p, _ := serveRemote(t)
			ctx := context.Background()
			if err := b.poll(ctx, false); err != nil {
				t.Fatal(err)
			}
			ch, _ := b.idOf(generalConv)
			reply := `{"id":"1700000400000","messagetype":"RichText/Html","content":"<p>oi <span itemscope itemtype=\"http://schema.skype.com/Mention\" itemid=\"0\">Alex</span></p>","from":"8:orgid:ana","conversationLink":"` + threadLink("1700000300000") + `","properties":{"mentions":"[{\"itemid\":0,\"mri\":\"8:orgid:me\",\"displayName\":\"Alex\",\"mentionType\":\"person\"}]"}}`
			page := reply
			if root != "" {
				page += "," + root
			}
			p.set("conversations/"+generalConv+";messageid=1700000300000/messages", `{"messages":[`+page+`]}`)
			p.set("conversations/"+generalConv+"/messages/1700000300000", `{"id":"1700000300000","messagetype":"RichText/Html","content":"<p>raiz</p>","from":"8:orgid:ana"}`)
			p.set("conversations/"+generalConv+"/messages", `{"messages":[`+reply+`]}`)
			before := b.Session().World.ActivityCount()
			if err := b.refresh(ctx, generalConv); err != nil {
				t.Fatal(err)
			}
			ts, _ := slackTS("1700000400000")
			if !b.Session().World.Has(ch, ts) {
				t.Fatal("the reply isn't here")
			}
			if got := b.Session().World.ActivityCount() - before; got != 1 {
				t.Errorf("%d items in Activity, want 1", got)
			}
			rootTS, _ := slackTS("1700000300000")
			if th := b.Session().World.ThreadOf(ch, rootTS); len(th) != 2 {
				t.Errorf("the thread has %d messages, want its post and the reply", len(th))
			}
		})
	}
}

// The replies of a deleted post still have a place.
func TestReplyToDeletedPost(t *testing.T) {
	b, p, _ := serveRemote(t)
	ctx := context.Background()
	if err := b.poll(ctx, false); err != nil {
		t.Fatal(err)
	}
	ch, _ := b.idOf(generalConv)
	reply := `{"messages":[{"id":"1700000400000","messagetype":"RichText/Html","content":"<p>ainda aqui</p>","from":"8:orgid:ana","conversationLink":"` + threadLink("1700000300000") + `"}]}`
	p.set("conversations/"+generalConv+";messageid=1700000300000/messages", reply)
	p.set("conversations/"+generalConv+"/messages", reply)
	p.set("conversations/"+generalConv+"/messages/1700000300000", `{"id":"1700000300000","messagetype":"RichText/Html","content":"","from":"8:orgid:ana","properties":{"deletetime":1700000500000}}`)
	if err := b.refresh(ctx, generalConv); err != nil {
		t.Fatal(err)
	}
	root, _ := slackTS("1700000300000")
	th := b.Session().World.ThreadOf(ch, root)
	if len(th) != 2 || th[0].Subtype != "tombstone" || th[1].Text != "ainda aqui" {
		t.Errorf("thread: %+v", th)
	}
}

// One failed request doesn't leave a new chat out until the app restarts.
func TestNewChatComesAfterAFailure(t *testing.T) {
	const conv = "19:nova@thread.v2"
	b, p, _ := serveRemote(t)
	ctx := context.Background()
	if err := b.poll(ctx, false); err != nil {
		t.Fatal(err)
	}
	p.set("/v1/users/ME/conversations?", `{"conversations":[{"id":"`+conv+`","lastMessage":{"id":"1700000900000","messagetype":"Text","content":"oi","from":"8:orgid:ana"}}]}`)
	p.set("/api/v1/teams/users/me/chats/"+conv, `"not a chat"`)
	if err := b.poll(ctx, false); err == nil {
		t.Fatal("the failure went unseen")
	}
	p.set("/api/v1/teams/users/me/chats/"+conv, `{"id":"`+conv+`","title":"Nova","members":[{"mri":"8:orgid:me"},{"mri":"8:orgid:ana"},{"mri":"8:orgid:novo"}],"lastMessage":{"id":"1700000900000"}}`)
	if err := b.poll(ctx, false); err != nil {
		t.Fatal(err)
	}
	if _, ok := b.idOf(conv); !ok {
		t.Error("the chat never came")
	}
}

// After a failure or a long time without asking, many conversations are
// asked for, whether or not the page saw a change.
func TestCatchUpAsksForMore(t *testing.T) {
	b, p, _ := serveRemote(t)
	ctx := context.Background()
	size := func() string {
		if err := b.poll(ctx, false); err != nil {
			t.Fatal(err)
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		for i := len(p.asked) - 1; i >= 0; i-- {
			if _, s, ok := strings.Cut(p.asked[i], "ME/conversations?view=msnp24Equivalent&startTime=0&pageSize="); ok {
				return s
			}
		}
		return ""
	}
	if got := size(); got != "100" {
		t.Errorf("at the start: %q", got)
	}
	if got := size(); got != "25" {
		t.Errorf("then: %q", got)
	}
	b.mu.Lock()
	b.polledAt = b.polledAt.Add(-time.Hour) // the Mac slept
	b.mu.Unlock()
	if got := size(); got != "100" {
		t.Errorf("after a sleep: %q", got)
	}
	b.mu.Lock()
	b.behind = true
	b.mu.Unlock()
	if got := size(); got != "100" {
		t.Errorf("after a failure: %q", got)
	}
}

// What comes while the app opens, between the list and the first poll, is
// told; what was there before isn't.
func TestMessageWhileOpeningIsTold(t *testing.T) {
	for name, at := range map[string]time.Duration{"since": time.Second, "before": -time.Hour} {
		b, p, _ := serveRemote(t)
		id := strconv.FormatInt(time.Now().Add(at).UnixMilli(), 10)
		p.set("/v1/users/ME/conversations?", `{"conversations":[{"id":"`+chatID+`","lastMessage":{"id":"`+id+`","messagetype":"Text","content":"cheguei","from":"8:orgid:ana"}}]}`)
		if err := b.poll(context.Background(), false); err != nil {
			t.Fatal(err)
		}
		ch, _ := b.idOf(chatID)
		ts, _ := slackTS(id)
		if got := b.Session().World.Has(ch, ts); got != (at > 0) {
			t.Errorf("%s: stored %v", name, got)
		}
	}
}
