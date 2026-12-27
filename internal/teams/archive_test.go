package teams

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testArchive(t *testing.T, dir string) *Archive {
	t.Helper()
	a, err := NewArchive(dir, bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestArchiveIsUnreadable(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "messages")
	a := testArchive(t, dir)
	a.add(chatID, []rawMessage{{ID: "1700000001000", Content: "segredo da loja", From: "8:orgid:ana"}}, true)
	a.Flush()
	es, _ := os.ReadDir(dir)
	if len(es) != 1 {
		t.Fatalf("%d files", len(es))
	}
	path := filepath.Join(dir, es[0].Name())
	b, _ := os.ReadFile(path)
	if i, _ := es[0].Info(); i.Mode().Perm() != 0o600 || bytes.Contains(b, []byte("segredo")) || strings.Contains(path, "chat@") {
		t.Error("the file tells what it has")
	}
	if got := testArchive(t, dir).read(chatID); len(got) != 1 || got[0].Content != "segredo da loja" {
		t.Errorf("read back %v", got)
	}
	other, _ := NewArchive(dir, bytes.Repeat([]byte{8}, 32))
	if other.read(chatID) != nil {
		t.Error("another key read it")
	}
	b[len(b)-1] ^= 1
	_ = os.WriteFile(path, b, 0o600)
	if a.read(chatID) != nil {
		t.Error("a damaged file was read")
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("the damaged file stayed")
	}
	a.add(chatID, []rawMessage{{ID: "1"}}, true)
	if err := a.Wipe(); err != nil {
		t.Fatal(err)
	}
	a.Flush()
	if _, err := os.Stat(dir); err == nil {
		t.Error("something stayed after the wipe")
	}
	if err := a.Reopen(); err != nil {
		t.Fatal(err)
	}
	a.add(chatID, []rawMessage{{ID: "1"}}, true)
	a.Flush()
	if len(a.read(chatID)) != 1 {
		t.Error("nothing kept after turning it on again")
	}
}

func TestArchiveLimits(t *testing.T) {
	var raws []rawMessage
	for i := range 150 {
		raws = append(raws, rawMessage{ID: "17000000" + string(rune('A'+i/26)) + string(rune('A'+i%26)), Content: "velha"})
	}
	got := fold(raws, []rawMessage{{ID: raws[149].ID, Content: "nova"}, {ID: raws[149].ID, Content: "versão anterior"}}, archiveKeep)
	if len(got) != archiveKeep || got[0].Content != "nova" {
		t.Errorf("%d kept, first %q", len(got), got[0].Content)
	}
	dir := t.TempDir()
	a := testArchive(t, dir)
	a.add("a", raws[:1], true)
	a.add("b", raws[:1], true)
	a.Flush()
	old := time.Now().Add(-archiveAge - time.Hour)
	_ = os.Chtimes(filepath.Join(dir, a.name("a")), old, old)
	a.prune(time.Now())
	if a.read("a") != nil || a.read("b") == nil {
		t.Error("the wrong one was thrown away")
	}
}

// A conversation shows from the disk before Teams answers, and once it does
// shows what Teams has: what was edited, deleted and written meanwhile.
func TestConversationFromDisk(t *testing.T) {
	b, p, call := serveRemote(t)
	ch, _ := b.idOf(chatID)
	b.remote.gate = make(chan struct{})
	a := testArchive(t, t.TempDir())
	b.KeepMessages(context.Background(), a)
	msg := func(id, text string) rawMessage {
		return rawMessage{ID: id, From: "8:orgid:ana", MessageType: "Text", Content: text, ConversationLink: "https://x/conversations/" + chatID}
	}
	a.add(chatID, []rawMessage{msg("1700000300000", "vai mudar"), msg("1700000200000", "vai sumir"), msg("1700000100000", "fica")}, true)
	a.Flush()
	texts := func() string {
		t.Helper()
		done := make(chan string, 1)
		go func() {
			var out []string
			ms, _ := call("conversations.history", "channel", ch, "limit", "50")["messages"].([]any)
			for _, m := range ms {
				out = append(out, m.(map[string]any)["text"].(string))
			}
			done <- strings.Join(out, "|")
		}()
		select {
		case s := <-done:
			return s
		case <-time.After(5 * time.Second):
			t.Fatal("the conversation waited for Teams")
			return ""
		}
	}
	if got := texts(); got != "vai mudar|vai sumir|fica" && !strings.HasPrefix(got, "vai mudar|vai sumir|fica|") {
		t.Fatalf("from the disk: %s", got)
	}
	p.set("conversations/"+chatID+"/messages", `{"messages":[
		{"id":"1700000400000","messagetype":"Text","content":"nova","from":"8:orgid:ana"},
		{"id":"1700000300000","messagetype":"Text","content":"mudou","from":"8:orgid:ana"},
		{"id":"1700000100000","messagetype":"Text","content":"fica","from":"8:orgid:ana"}]}`)
	close(b.remote.gate)
	b.checkKept()
	if got := texts(); !strings.HasPrefix(got, "nova|mudou|fica") || strings.Contains(got, "sumir") {
		t.Errorf("after Teams answered: %s", got)
	}
	a.Flush()
	if got := a.read(chatID); len(got) != 3 || got[1].Content != "mudou" {
		t.Errorf("kept for the next start: %d messages", len(got))
	}
}
