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

	clock := time.Now().UnixMilli()
	var said []obj
	tell := func(kind, content string) {
		clock += 7
		id := strconv.FormatInt(clock, 10)
		p.mu.Lock()
		said = append([]obj{{"id": id, "messagetype": "ThreadActivity/" + kind, "content": content, "from": "https://x/v1/users/ME/contacts/" + conv,
			"conversationLink": "https://x/v1/users/ME/conversations/" + conv, "properties": obj{}}}, said...)
		p.mu.Unlock()
		b.pushed(`{"channel":"event","eventKind":"thread_activity","conversationId":"` + conv + `"}`)
	}
	p.mu.Lock()
	p.hook = func(method, u, _ string, _ bool) (int, string) {
		if method == http.MethodGet && strings.Contains(u, "/conversations/"+"19%3Am%40thread.v2"+"/messages") || strings.Contains(u, "/conversations/"+conv+"/messages") {
			return 200, jsonOf(obj{"messages": said})
		}
		return 0, ""
	}
	p.mu.Unlock()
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
