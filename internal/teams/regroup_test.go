package teams

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/store"
)

// happens has Teams say what happens in conv, as it happens.
func happens(b *Bridge, p *fakePage, conv string) func(kind, content string) {
	clock := time.Now().UnixMilli()
	var said []obj
	p.mu.Lock()
	before := p.hook
	p.hook = func(method, u, body string, again bool) (int, string) {
		if method == http.MethodGet && strings.Contains(u, "/conversations/"+conv+"/messages") {
			return 200, jsonOf(obj{"messages": said})
		}
		if before != nil {
			return before(method, u, body, again)
		}
		return 0, ""
	}
	p.mu.Unlock()
	return func(kind, content string) {
		clock += 7
		p.mu.Lock()
		said = append([]obj{{"id": strconv.FormatInt(clock, 10), "messagetype": "ThreadActivity/" + kind, "content": content, "from": "https://x/v1/users/ME/contacts/" + conv,
			"conversationLink": "https://x/v1/users/ME/conversations/" + conv, "properties": obj{}}}, said...)
		p.mu.Unlock()
		b.pushed(`{"channel":"event","eventKind":"thread_activity","conversationId":"` + conv + `"}`)
	}
}

// A channel that somebody renames or deletes is so here, without waiting for the
// teams to be read again by the clock.
func TestChannelFollowsTeams(t *testing.T) {
	soon := relistSoon
	relistSoon = 20 * time.Millisecond
	t.Cleanup(func() { relistSoon = soon })
	b, p, call := serveRemoteAs(t, true)
	const conv = "19:n@thread.tacv2"
	p.teams(`,{"id":"` + conv + `","displayName":"novo","isFavorite":true}`)
	b.refreshChannels(t.Context())
	listed := func(name string) bool {
		in, _ := names(call("search.modules.channels", "query", ""))
		return slices.Contains(in, name)
	}
	if !listed("novo") {
		t.Fatal("no channel to begin with")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go b.drain(ctx)
	lists := func() int { return p.count("/teams/users/me?") }
	tell, was := happens(b, p, conv), lists()

	tell("AddMember", "<addmember><target>8:orgid:ana</target></addmember>")
	time.Sleep(150 * time.Millisecond)
	if lists() != was {
		t.Error("the teams were read again for somebody who came")
	}
	p.teams(`,{"id":"` + conv + `","displayName":"outro","isFavorite":true}`)
	tell("TopicTopicUpdated", `{"user":"8:orgid:ana","oldvalue":"novo","newvalue":"outro"}`)
	eventually(t, "the new name never came", func() bool { return listed("outro") && !listed("novo") })
	p.teams("")
	tell("DeleteMember", "<deletemember><target>"+b.tenant.Self+"</target></deletemember>")
	eventually(t, "the viewer is out of it, and it is still here", func() bool { return !listed("outro") })
}

// A group that others rename, join and leave while the app is open has its new
// name and people in the sidebar, and goes when the viewer is out of it.
func TestGroupFollowsTeams(t *testing.T) {
	b, p, _ := serveRemoteAs(t, true)
	const conv = "19:m@thread.v2"
	ch, _ := b.idOf(conv)
	c, err := b.Session().NewClient()
	if err != nil {
		t.Fatal(err)
	}
	svc := core.New(c, store.New(t.TempDir()))
	t.Cleanup(svc.Shutdown)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := svc.Boot(ctx); err != nil {
		t.Fatal(err)
	}
	svc.NotSlack = true
	svc.SetRealtime(true)
	eventually(t, "no socket", func() bool { return b.Session().FS.Sockets() > 0 })
	go b.drain(ctx)

	tell := happens(b, p, conv)
	people := func() []string {
		b.umu.RLock()
		defer b.umu.RUnlock()
		return slices.Sorted(slices.Values(b.members[ch]))
	}
	first, caio := b.userID("8:live:fora"), b.userID("8:orgid:caio")
	name := func() string { c, _ := svc.Conv(ch); return c.Name }

	tell("TopicUpdate", "<topicupdate><eventtime>1</eventtime><initiator>8:orgid:ana</initiator><value>Obra &amp; prazo</value></topicupdate>")
	eventually(t, "the new name never came", func() bool { return name() == "Obra & prazo" })

	tell("AddMember", "<addmember><initiator>8:orgid:ana</initiator><target>8:orgid:caio</target></addmember>")
	eventually(t, "who came isn't in it", func() bool { return slices.Contains(people(), caio) })
	members := func() []string {
		if c, ok := svc.S.Conv(ch); ok {
			return c.Members
		}
		return nil
	}
	eventually(t, "nor for the app", func() bool { return slices.Contains(members(), caio) })

	tell("DeleteMember", "<deletemember><initiator>8:orgid:ana</initiator><target>8:orgid:caio</target></deletemember>")
	eventually(t, "who left is still in it", func() bool { return !slices.Contains(people(), caio) && !slices.Contains(members(), caio) })
	if !slices.Contains(people(), first) || !slices.Contains(people(), demo.SelfID) || name() != "Obra & prazo" {
		t.Errorf("the others: %v, and the name %q", people(), name())
	}

	tell("TopicUpdate", "<topicupdate><initiator>8:orgid:ana</initiator><value></value></topicupdate>")
	eventually(t, "the name taken away stayed", func() bool { return !strings.Contains(name(), "Obra") })

	there := func() bool {
		for _, s := range svc.SnapshotNow().Sections {
			if slices.Contains(s.Channels, ch) {
				return true
			}
		}
		return false
	}
	if !there() {
		t.Fatal("not in the sidebar to begin with")
	}
	tell("DeleteMember", "<deletemember><initiator>"+b.tenant.Self+"</initiator><target>"+b.tenant.Self+"</target></deletemember>")
	eventually(t, "the group left on the phone is still here", func() bool { return !there() })
	tell("AddMember", "<addmember><initiator>8:orgid:ana</initiator><target>"+b.tenant.Self+"</target></addmember>")
	eventually(t, "brought back into it, it isn't here", there)
}

// bootOn is the app on b, with what Teams says coming in.
func bootOn(t *testing.T, b *Bridge) *core.App {
	t.Helper()
	c, err := b.Session().NewClient()
	if err != nil {
		t.Fatal(err)
	}
	svc := core.New(c, store.New(t.TempDir()))
	t.Cleanup(svc.Shutdown)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	if err := svc.Boot(ctx); err != nil {
		t.Fatal(err)
	}
	svc.NotSlack = true
	svc.SetRealtime(true)
	eventually(t, "no socket", func() bool { return b.Session().FS.Sockets() > 0 })
	go b.drain(ctx)
	return svc
}

func inSidebar(svc *core.App, ch string) bool {
	return slices.ContainsFunc(svc.SnapshotNow().Sections, func(s core.Section) bool { return slices.Contains(s.Channels, ch) })
}

// A group begun here follows Teams as the others do, from its first message on.
func TestGroupBegunHereFollowsTeams(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	const conv = "19:feito@thread.v2"
	p.set("graph.microsoft.com/v1.0/users", `{"value":[{"id":"zoe","displayName":"Zoe Rascunho","mail":"zoe@contoso.example","jobTitle":"Dev"}]}`)
	p.set("POST /v1/threads", `{"id":"`+conv+`"}`)
	p.set("POST "+conv+"/messages", `{"OriginalArrivalTime":1700000100000}`)
	p.set("threads/"+conv+"/members?", `{"members":[{"id":"8:orgid:me"},{"id":"8:orgid:ana"},{"id":"8:orgid:zoe"}]}`)
	svc := bootOn(t, b)
	b.FindPeople("zoe")
	res := call("conversations.open", "users", b.userID("8:orgid:zoe")+","+b.userID("8:orgid:ana"))
	c, _ := res["channel"].(map[string]any)
	ch, _ := c["id"].(string)
	if r := call("chat.postMessage", "channel", ch, "text", "oi"); r["ok"] != true {
		t.Fatalf("%v, in %v", r, res)
	}
	eventually(t, "it isn't in the sidebar", func() bool { return inSidebar(svc, ch) })
	name := func() string { c, _ := svc.Conv(ch); return c.Name }

	tell := happens(b, p, conv)
	for _, want := range []string{"Obra", "Obra nova"} { // the second: it is still this conversation
		tell("TopicUpdate", "<topicupdate><initiator>8:orgid:ana</initiator><value>"+want+"</value></topicupdate>")
		eventually(t, "the name "+want+" never came", func() bool { return name() == want })
	}
	if id, _ := b.idOf(conv); id != ch {
		t.Errorf("it is %q now; was %q", id, ch)
	}
	tell("DeleteMember", "<deletemember><initiator>8:orgid:ana</initiator><target>"+b.tenant.Self+"</target></deletemember>")
	eventually(t, "the viewer is out of it, and it is still here", func() bool { return !inSidebar(svc, ch) })
	tell("AddMember", "<addmember><initiator>8:orgid:ana</initiator><target>"+b.tenant.Self+"</target></addmember>")
	eventually(t, "brought back into it, it isn't here", func() bool { return inSidebar(svc, ch) })
}

// Teams tells of a group begun here while its answer that it was made is on the way: it is one
// conversation, whichever comes first.
func TestGroupBegunHereIsOne(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	const conv = "19:feito@thread.v2"
	p.set("graph.microsoft.com/v1.0/users", `{"value":[{"id":"zoe","displayName":"Zoe Rascunho","mail":"zoe@contoso.example","jobTitle":"Dev"}]}`)
	p.set("POST "+conv+"/messages", `{"OriginalArrivalTime":1700000100000}`)
	p.set("threads/"+conv+"/members?", `{"members":[{"id":"8:orgid:me"},{"id":"8:orgid:ana"},{"id":"8:orgid:zoe"}]}`)
	looked := make(chan struct{})
	var once sync.Once
	p.mu.Lock()
	p.hook = func(method, u, _ string, _ bool) (int, string) {
		switch {
		case method == http.MethodPost && strings.HasSuffix(u, "/v1/threads"):
			b.pushed(`{"channel":"event","eventKind":"thread_activity","conversationId":"` + conv + `"}`)
			p.mu.Unlock()
			select {
			case <-looked:
			case <-time.After(5 * time.Second):
			}
			time.Sleep(200 * time.Millisecond) // it has what it asked for of the group
			p.mu.Lock()
			return 200, `{"id":"` + conv + `"}`
		case method == http.MethodGet && strings.Contains(u, "/me/chats/"+conv):
			once.Do(func() { close(looked) })
			return 200, `{"id":"` + conv + `","members":[{"mri":"8:orgid:me"},{"mri":"8:orgid:ana"},{"mri":"8:orgid:zoe"}],"lastMessage":{"id":"1700000000500","messageType":"ThreadActivity/AddMember"}}`
		}
		return 0, ""
	}
	p.mu.Unlock()
	svc := bootOn(t, b)
	b.FindPeople("zoe")
	c, _ := call("conversations.open", "users", b.userID("8:orgid:zoe")+","+b.userID("8:orgid:ana"))["channel"].(map[string]any)
	ch, _ := c["id"].(string)
	if r := call("chat.postMessage", "channel", ch, "text", "oi"); r["ok"] != true {
		t.Fatal(r)
	}
	eventually(t, "it isn't in the sidebar", func() bool { return inSidebar(svc, ch) })
	time.Sleep(300 * time.Millisecond)
	if other := slackID("G", conv); other == ch || inSidebar(svc, other) {
		t.Error("it is in the sidebar twice")
	}
	if id, _ := b.idOf(conv); id != ch {
		t.Errorf("it is %q; was %q", id, ch)
	}
	b.umu.RLock()
	defer b.umu.RUnlock()
	n := 0
	for _, c := range b.tenant.Chats {
		if c.ID == conv {
			n++
		}
	}
	if n != 1 {
		t.Errorf("it is %d times in the list for the next start", n)
	}
}

// A group the viewer left isn't back the next time the app opens: neither one
// left with the app open, nor one left while it was closed, which Teams' list
// goes on having.
func TestGroupLeftStaysAway(t *testing.T) {
	const conv, list = "19:m@thread.v2", "/api/csa/amer/api/v3/teams/users/me"
	for _, how := range []string{"app open", "app closed", "here"} {
		t.Run(how, func(t *testing.T) {
			b, p, call := serveRemoteAs(t, true)
			ch, _ := b.idOf(conv)
			svc := bootOn(t, b)
			path := filepath.Join(t.TempDir(), "list.json")
			b.SnapshotTo(path)
			if !inSidebar(svc, ch) {
				t.Fatal("not there to begin with")
			}
			if how == "app open" {
				happens(b, p, conv)("DeleteMember", "<deletemember><initiator>8:orgid:ana</initiator><target>"+b.tenant.Self+"</target></deletemember>")
				eventually(t, "still here", func() bool { return !inSidebar(svc, ch) })
			}
			if how == "here" { // and Teams says nothing of it to who is out
				p.set("DELETE "+conv+"/members/", "{}")
				if r := call("conversations.leave", "channel", ch); r["ok"] != true {
					t.Fatal(r)
				}
			}
			b.snap()

			again := Resume(path, &Browser{}, true)
			if again == nil {
				t.Fatal("not resumed")
			}
			again.remote.page, again.WithAgent = p, true
			ln, err := Listen()
			if err != nil {
				t.Fatal(err)
			}
			if err := again.Serve(ln); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(again.Close)
			svc = bootOn(t, again)
			if was := how == "app closed"; inSidebar(svc, ch) != was {
				t.Errorf("before Teams answers: in the sidebar %v", !was)
			}

			p.mu.Lock()
			var all map[string]any
			_ = json.Unmarshal([]byte(p.answer[list]), &all)
			for _, c := range all["chats"].([]any) {
				if c := c.(map[string]any); c["id"] == conv {
					c["lastJoinAt"], c["lastLeaveAt"] = "2026-01-02T10:00:00Z", "2026-03-04T10:00:00Z"
					c["members"] = slices.DeleteFunc(c["members"].([]any), func(m any) bool { return m.(map[string]any)["mri"] == b.tenant.Self })
				}
			}
			p.answer[list] = jsonOf(all)
			p.mu.Unlock()
			tn, err := (&Remote{page: p, write: true}).tenant(context.WithValue(context.Background(), openingKey{}, true))
			if err != nil {
				t.Fatal(err)
			}
			again.catchUp(tn)
			close(again.remote.gate)
			eventually(t, "it is in the sidebar, and the viewer isn't in it", func() bool { return !inSidebar(svc, ch) })
			time.Sleep(300 * time.Millisecond)
			if inSidebar(svc, ch) {
				t.Error("it came back")
			}
		})
	}
}

// A chat begun here that Teams also tells of is one in the list, whoever comes
// first.
func TestChatBegunHereIsOne(t *testing.T) {
	b, _, _ := serveRemoteAs(t, true)
	const conv = "19:feito@thread.v2"
	count := func() (n int) {
		b.umu.RLock()
		defer b.umu.RUnlock()
		for _, c := range b.tenant.Chats {
			if c.ID == conv {
				n++
			}
		}
		return n
	}
	for range 2 {
		b.chatIs(Chat{ID: conv, Members: []string{b.tenant.Self, "8:orgid:ana", "8:orgid:caio"}, Open: true})
	}
	if n := count(); n != 1 {
		t.Errorf("%d of it", n)
	}
	b.leftChat(conv)
	b.umu.RLock()
	defer b.umu.RUnlock()
	c := b.tenant.Chats[slices.IndexFunc(b.tenant.Chats, func(c Chat) bool { return c.ID == conv })]
	if c.Open || !c.Left || slices.Contains(c.Members, b.tenant.Self) {
		t.Errorf("left: %+v", c)
	}
}

// Somebody new is written to before Teams has confirmed the sign-in: the list
// that comes first doesn't wait for the chat that is made after it.
func TestNewChatAsTheAppOpens(t *testing.T) {
	for _, one := range []bool{true, false} {
		b, p, _ := serveRemoteAs(t, true)
		const conv = "19:feito@thread.v2"
		p.set("POST "+conv+"/messages", `{"OriginalArrivalTime":1700000100000}`)
		p.set("/v1/threads", `{"id":"`+conv+`"}`)
		path := filepath.Join(t.TempDir(), "list.json")
		b.SnapshotTo(path)
		b.snap()
		again := Resume(path, &Browser{}, true)
		if again == nil {
			t.Fatal("not resumed")
		}
		again.remote.page, again.WithAgent = p, true
		ln, err := Listen()
		if err == nil {
			err = again.Serve(ln)
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(again.Close)
		bootOn(t, again)
		again.meet("8:orgid:zoe", "Zoe Rascunho")
		who := []string{again.userID("8:orgid:zoe")}
		if !one {
			who = append(who, again.userID("8:orgid:ana"))
		}
		ch, ok := again.Start(who)
		if !ok || again.unborn[ch] == nil {
			t.Fatalf("%v isn't a chat of its own", who)
		}
		sent := make(chan error, 1)
		go func() { _, err := again.Send(ch, slack.Message{Text: "oi"}); sent <- err }()
		time.Sleep(200 * time.Millisecond)
		now := b.tenant // with a group begun somewhere else meanwhile
		now.Chats = append(slices.Clone(now.Chats), Chat{ID: "19:outro@thread.v2", Members: []string{now.Self, "8:orgid:ana", "8:orgid:zoe"}, Open: true})
		opened := make(chan struct{})
		go func() { again.catchUp(now); close(again.remote.gate); close(opened) }()
		select {
		case <-opened:
		case <-time.After(5 * time.Second):
			t.Fatal("the list waits for the message")
		}
		if err := <-sent; err != nil {
			t.Errorf("the message: %v", err)
		}
		if _, ok := again.idOf("19:outro@thread.v2"); !ok {
			t.Error("the list didn't come")
		}
	}
}
