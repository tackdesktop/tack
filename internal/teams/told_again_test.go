package teams

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/fakeslack"
)

// An edit, a reaction or a removal of a message far back shows at once.
func TestChangeOfAnOldMessage(t *testing.T) {
	b, p, _ := serveRemote(t)
	ctx := context.Background()
	ch, _ := b.idOf(chatID)
	b.load(ch, false)
	const old = "1700000001000"
	ts, _ := slackTS(old)
	if !b.Session().World.Has(ch, ts) {
		t.Fatal("the message isn't loaded")
	}
	// the last messages no longer reach it
	p.set("conversations/"+chatID+"/messages", `{"messages":[{"id":"1700000002000","messagetype":"RichText/Html","content":"<p>oi</p>","from":"8:orgid:ana"}]}`)
	push := func() {
		b.pushed(`{"channel":"event","eventKind":"message_update","conversationId":"` + chatID + `","messageId":"` + old + `"}`)
		if err := b.refresh(ctx, chatID); err != nil {
			t.Fatal(err)
		}
	}
	text := func() string {
		if th := b.Session().World.ThreadOf(ch, ts); len(th) > 0 {
			return th[0].Text
		}
		return "(gone)"
	}
	p.set("conversations/"+chatID+"/messages/"+old, `{"id":"`+old+`","messagetype":"Text","content":"mudou","from":"8:orgid:me","properties":{"edittime":"1700000009000"}}`)
	if push(); text() != "mudou" {
		t.Errorf("edited: %q", text())
	}
	p.set("conversations/"+chatID+"/messages/"+old, `{"id":"`+old+`","messagetype":"Text","content":"","from":"8:orgid:me","properties":{"deletetime":1700000009500}}`)
	if push(); text() != "(gone)" {
		t.Errorf("deleted: %q", text())
	}
	if n := p.count("/messages/" + old); n != 2 {
		t.Errorf("read %d times, want 2", n)
	}
}

// A refused token is replaced once, not on every request.
func TestRefusedTokenIsReplaced(t *testing.T) {
	b, p, _ := serveRemote(t)
	var asked []bool
	good := false
	p.hook = func(_, url, _ string, fresh bool) (int, string) {
		if !strings.Contains(url, "/me/x") {
			return 0, ""
		}
		asked = append(asked, fresh)
		if good = good || fresh; good && !strings.HasSuffix(url, "never") {
			return 200, `{}`
		}
		return 401, `null`
	}
	get := func(u string) error {
		return b.remote.do(context.Background(), "x", "GET", audCSA, "https://teams.microsoft.com/api/csa/amer/me/"+u, nil, nil)
	}
	if err := get("x"); err != nil || len(asked) != 2 || asked[0] || !asked[1] {
		t.Fatalf("%v, asked %v", err, asked)
	}
	asked = nil
	if err := get("x-never"); !isStatus(err, 401) || len(asked) != 1 {
		t.Errorf("%v, asked %v: want the refusal, and no new token so soon", err, asked)
	}
}

// How far the viewer read reaches Teams even when the first try fails.
func TestReadIsToldAgain(t *testing.T) {
	defer func(d time.Duration) { readRest = d }(readRest)
	readRest = time.Millisecond
	b, p, _ := serveRemoteAs(t, true)
	n := 0
	done := make(chan bool, 1)
	p.mu.Lock()
	p.hook = func(method, url, _ string, _ bool) (int, string) {
		if method != "PUT" || !strings.Contains(url, "consumptionhorizon") {
			return 0, ""
		}
		if n++; n < 3 {
			return 500, "null"
		}
		done <- true
		return 200, "null"
	}
	p.mu.Unlock()
	ch, _ := b.idOf(chatID)
	b.Read(ch, "1700000002.000000")
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Teams never heard of it")
	}
}

// A draft with a file keeps what was written; a file alone has nothing to keep.
func TestDraftWithAFileKeepsItsText(t *testing.T) {
	b, _, _ := serveRemote(t)
	fs := b.Session().FS
	fs.KeepDraft(fakeslack.Draft{ID: "Dr1", FileIDs: []string{"F1"}, Blocks: []byte(`[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"quase pronto"}]}]}]`)})
	fs.KeepDraft(fakeslack.Draft{ID: "Dr2", FileIDs: []string{"F2"}, Blocks: []byte(`[]`)})
	raw, err := b.Session().World.State("me")
	if err != nil || !strings.Contains(string(raw), "quase pronto") || strings.Contains(string(raw), "F1") || strings.Contains(string(raw), "Dr2") {
		t.Errorf("%v: %s", err, raw)
	}
}

// What one account set up isn't the next one's.
func TestSettingsAreOneAccounts(t *testing.T) {
	b, _, _ := serveRemote(t)
	path := filepath.Join(t.TempDir(), "state.json")
	if b.Keep(path) {
		t.Error("no file, and it is somebody's")
	}
	b.Session().FS.KeepDraft(fakeslack.Draft{ID: "Dr1", Blocks: []byte(`[{"text":"rascunho"}]`)})
	b.save()
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), `"owner":"8:orgid:me"`) || !strings.Contains(string(raw), "rascunho") {
		t.Fatalf("saved %s", raw)
	}
	same, _, _ := serveRemote(t)
	if same.Keep(path) || len(same.Session().FS.KeptDrafts()) != 1 {
		t.Error("the same account lost its draft")
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(raw), "orgid:me", "orgid:ana", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	other, _, _ := serveRemote(t)
	if !other.Keep(path) || len(other.Session().FS.KeptDrafts()) != 0 {
		t.Error("another account got the draft")
	}
}
