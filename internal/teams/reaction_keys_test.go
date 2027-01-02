package teams

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/some-du6e/clack/internal/demo"
)

// Two of Teams' reactions that are one emoji here are one reaction, each person once; taking
// it away takes those the viewer has in Teams, whichever they are.
func TestReactionsOfOneEmoji(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	dm := b.byConv[chatID]
	const at = "conversations/" + chatID + "/messages/1700000002000"
	who := func(names ...string) (us []any) {
		for _, n := range names {
			us = append(us, obj{"mri": "8:orgid:" + n, "time": 1})
		}
		return us
	}
	keys, _ := json.Marshal([]any{obj{"key": "sad", "users": who("ana")}, obj{"key": "1f622_cry", "users": who("ana", "me")}})
	raw := rawOf("<p>oi</p>", map[string]any{"emotions": string(keys)})
	raw.ID = "1700000002000"
	out, _, _, ok := b.translate(raw)
	if !ok || len(out.Reactions) != 1 || out.Reactions[0].Name != "cry" || out.Reactions[0].Count != 2 || !slices.Contains(out.Reactions[0].Users, demo.SelfID) {
		t.Fatalf("%+v", out.Reactions)
	}
	msg, _ := json.Marshal(raw)

	p.set(at+"?", string(msg))
	p.set("DELETE "+at+"/properties?name=emotions", `null`)
	call("conversations.history", "channel", dm)
	if err := b.React(dm, "1700000002.000000", "cry", false); err != nil {
		t.Fatal(err)
	}
	last := func() string {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.sent[len(p.sent)-1]
	}
	if !strings.Contains(last(), "1f622_cry") {
		t.Errorf("took away %s", last())
	}
	p.mu.Lock() // and can't read it: the one it puts
	delete(p.answer, at+"?")
	p.mu.Unlock()
	if err := b.React(dm, "1700000002.000000", "cry", false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(last(), `"sad"`) {
		t.Errorf("took away %s", last())
	}
}
