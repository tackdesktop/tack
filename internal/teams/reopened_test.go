package teams

import (
	"context"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/store"
)

// A conversation on show from the disk learns, once Teams answers, what
// happened to its messages while the app was closed: the client only asks
// for the ones after the last it has.
func TestReopenedConversationIsUpToDate(t *testing.T) {
	b, p, _ := serveRemote(t)
	ch, _ := b.idOf(teamID)
	b.remote.gate = make(chan struct{})
	a := testArchive(t, t.TempDir())
	b.KeepMessages(context.Background(), a)
	link := "https://x/conversations/" + teamID
	a.add(teamID, []rawMessage{
		{ID: "1700000300000", From: "8:orgid:ana", MessageType: "Text", Content: "ultima", ConversationLink: link},
		{ID: "1700000100000", From: "8:orgid:ana", MessageType: "Text", Content: "aberto", ConversationLink: link}}, true)
	a.Flush()

	c, err := b.Session().NewClient()
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(t.TempDir())
	svc := core.New(c, st)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := svc.Boot(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Shutdown)
	if _, err := svc.History(ctx, ch, ""); err != nil {
		t.Fatal(err)
	}
	svc.SetRealtime(true)
	find := func(ts string) (slack.Message, bool) { return st.Find(ch, ts) }
	if m, ok := find("1700000100.000000"); !ok || m.Text != "aberto" || m.ReplyCount != 0 {
		t.Fatalf("from the disk: %v %+v", ok, m)
	}
	eventually(t, "no socket", func() bool { return b.Session().FS.Sockets() > 0 })

	p.set("conversations/"+teamID+"/messages", `{"messages":[
		{"id":"1700000400000","messagetype":"Text","content":"resposta","from":"8:orgid:ana","rootMessageId":"1700000100000","conversationLink":"`+link+`;messageid=1700000100000"},
		{"id":"1700000300000","messagetype":"Text","content":"ultima","from":"8:orgid:ana","conversationLink":"`+link+`"},
		{"id":"1700000100000","messagetype":"Text","content":"resolvido","from":"8:orgid:ana","conversationLink":"`+link+`"}]}`)
	close(b.remote.gate)
	b.checkKept()
	b.Session().FS.DropSockets()
	eventually(t, "the client still shows the old message", func() bool {
		m, _ := find("1700000100.000000")
		return m.Text == "resolvido" && m.ReplyCount == 1
	})
	if _, loose := find("1700000400.000000"); loose {
		if m, _ := find("1700000400.000000"); m.ThreadTS != "1700000100.000000" {
			t.Errorf("the reply is loose: %+v", m)
		}
	}
}
