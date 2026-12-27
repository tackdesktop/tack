package teams

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/store"
)

// A click opens the form in the client that made it, with what it needs to
// be drawn, and what is wrong with it comes back to the right field.
func TestFormInClient(t *testing.T) {
	b, p, _ := serveRemoteAs(t, true)
	p.set("graph.microsoft.com/v1.0/me/calendarView?", `{"value":[]}`)
	if err := b.readCalendar(context.Background(), time.Now()); err != nil {
		t.Fatal(err)
	}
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
	svc.SetRealtime(true)
	eventually(t, "no socket", func() bool { return b.Session().FS.Sockets() > 0 })
	ix := svc.Interactive()
	views, stop := ix.Subscribe()
	defer stop()
	agenda := b.sess.World.Latest(calConv, 1)[0]
	if _, err := ix.BlockActionSend(ctx, core.BlockAction{ServiceID: agenda.BotID, Container: core.ActionContainer{Type: "message", ChannelID: calConv, MessageTS: agenda.TS},
		Action: json.RawMessage(`{"type":"button","action_id":"` + calNew + `","block_id":"calbuttons","value":"` + calNew + `"}`)}); err != nil {
		t.Fatal(err)
	}
	var v *core.View
	for v == nil {
		select {
		case e := <-views:
			if e.Kind == "opened" {
				v = e.View
			}
		case <-ctx.Done():
			t.Fatal("the form never opened")
		}
	}
	raw, _ := json.Marshal(v.Blocks)
	var blocks []map[string]any
	if err := json.Unmarshal(raw, &blocks); err != nil || len(blocks) != 8 || v.Title == nil || v.Submit == nil {
		t.Fatalf("%v: %d blocks, title %v", err, len(blocks), v.Title)
	}
	res, err := ix.SubmitView(ctx, v.ID, json.RawMessage(`{"title":{"v":{"type":"plain_text_input","value":""}}}`))
	if err != nil || res.Errors["title"] == "" {
		t.Errorf("an empty form: %+v, %v", res, err)
	}
}

// Whoever posted a card, the client can send its clicks.
func TestCardsTakeClicks(t *testing.T) {
	b, _, _ := serveRemote(t)
	raw, _ := json.Marshal([]any{map[string]any{"contentType": "application/vnd.microsoft.card.adaptive", "content": `{"type":"AdaptiveCard","actions":[{"type":"Action.Submit","title":"Assumir"}]}`}})
	for _, from := range []string{"28:" + botID, "8:orgid:ana"} {
		m, _, _, ok := b.translate(rawMessage{ID: "1700000300000", From: from, MessageType: "RichText/Html", ConversationLink: "https://x/conversations/" + chatID, Properties: map[string]json.RawMessage{"cards": raw}})
		if !ok || m.BotID == "" || m.BotProfile == nil {
			t.Errorf("%s: %v %q", from, ok, m.BotID)
		}
	}
	if m, _, _, _ := b.translate(rawMessage{ID: "1700000300000", From: "8:orgid:ana", MessageType: "Text", Content: "oi", ConversationLink: "https://x/conversations/" + chatID}); m.BotID != "" {
		t.Error("a person is a bot")
	}
}
