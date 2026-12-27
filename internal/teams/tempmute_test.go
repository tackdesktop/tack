package teams

import (
	"context"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/store"
)

// Muting for an hour is Tack's own: Teams has no such thing, and muting there
// would last for good if Tack weren't open to undo it. It outlives a restart.
func TestMuteForAWhile(t *testing.T) {
	b, p, _ := serveRemoteAs(t, true)
	client := func(b *Bridge) *core.App {
		t.Helper()
		c, err := b.Session().NewClient()
		if err != nil {
			t.Fatal(err)
		}
		svc := core.New(c, store.New(t.TempDir()))
		t.Cleanup(svc.Shutdown)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := svc.Boot(ctx); err != nil {
			t.Fatal(err)
		}
		return svc
	}
	svc := client(b)
	dm, ch := b.byConv[chatID], b.byConv["19:t@thread.tacv2"]
	until := time.Now().Add(time.Hour).Unix()
	for _, id := range []string{dm, ch} {
		if err := svc.TempMute(context.Background(), id, until); err != nil {
			t.Fatal(err)
		}
		if n := svc.NotifyPrefs(id); n.TempMuteExp != until {
			t.Errorf("%s: until %d, want %d", id, n.TempMuteExp, until)
		}
	}
	if n := p.count("name=alerts") + p.count("name="+channelLevel); n != 0 {
		t.Errorf("Teams was told, %d times", n)
	}
	kept, err := b.sess.World.State("me")
	if err != nil {
		t.Fatal(err)
	}

	again, _, _ := serveRemoteAs(t, true)
	if err := again.sess.World.Restore(kept); err != nil {
		t.Fatal(err)
	}
	if n := client(again).NotifyPrefs(again.byConv[chatID]); n.TempMuteExp != until {
		t.Errorf("after a restart: until %d, want %d", n.TempMuteExp, until)
	}
}
