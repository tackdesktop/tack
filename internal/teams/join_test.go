package teams

import (
	"context"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/store"
)

// Joining a channel, as the client does it: afterwards it is one of the
// viewer's, not a preview with a Join button.
func TestJoinInClient(t *testing.T) {
	b, p, _ := serveRemoteAs(t, true)
	p.set("/v1/users/ME/conversations/19:x@thread.tacv2?view", `{"memberProperties":{},"properties":{}}`)
	p.set("PUT /v1/threads/19:x@thread.tacv2/members/", "null")
	p.set("PUT /v1/users/ME/conversations/19:x@thread.tacv2/properties", "null")
	c, err := b.Session().NewClient()
	if err != nil {
		t.Fatal(err)
	}
	svc := core.New(c, store.New(t.TempDir()))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := svc.Boot(ctx); err != nil {
		t.Fatal(err)
	}
	hidden := slackID("C", "19:x@thread.tacv2")
	before, ok := svc.ResolveConv(ctx, hidden)
	if !ok || !before.Preview {
		t.Fatalf("before: known %v, preview %v", ok, before.Preview)
	}
	t.Log("temporário:", svc.CanTempJoin(hidden))
	v, err := svc.JoinFor(ctx, hidden, "")
	if err != nil {
		t.Fatal(err)
	}
	if v.Preview || !v.Member {
		t.Errorf("the join answered preview %v, member %v", v.Preview, v.Member)
	}
	after, ok := svc.Conv(hidden)
	if !ok || after.Preview {
		t.Errorf("after: known %v, preview %v", ok, after.Preview)
	}
}
