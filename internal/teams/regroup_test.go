package teams

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/demo"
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
