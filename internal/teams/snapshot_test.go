package teams

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/slack"
)

func TestResume(t *testing.T) {
	b, p, _ := serveRemoteAs(t, true)
	path := filepath.Join(t.TempDir(), "list.json")
	b.SnapshotTo(path)
	b.snap()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, said := range []string{"<p>", "oi", "resposta"} {
		if strings.Contains(string(raw), `"`+said) {
			t.Errorf("the list on disk has a message in it: %q", said)
		}
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}

	// what the next run opens with
	again := Resume(path, &Browser{}, true)
	if again == nil {
		t.Fatal("not resumed")
	}
	if Resume(path, &Browser{first: true}, true) != nil {
		t.Error("resumed without a sign-in")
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
	w := again.Session().World
	dm, _ := again.idOf(chatID)
	if dm == "" || len(again.sections()) != len(b.sections()) {
		t.Fatalf("resumed with %d sections, not %d", len(again.sections()), len(b.sections()))
	}
	loaded := make(chan error, 1)
	go func() { _, err := again.load(dm, false); loaded <- err }()
	select {
	case <-loaded:
		t.Fatal("read Teams before the sign-in was confirmed")
	case <-time.After(50 * time.Millisecond):
	}

	// meanwhile: a new chat, a new person and a message
	p.mu.Lock()
	var all map[string]any
	_ = json.Unmarshal([]byte(p.answer["/api/csa/amer/api/v3/teams/users/me"]), &all)
	chat := map[string]any{"id": "19:nova@thread.v2", "title": "Grupo novo", "members": []any{map[string]any{"mri": "8:orgid:me"}, map[string]any{"mri": "8:orgid:ana"}, map[string]any{"mri": "8:orgid:bia"}},
		"lastMessage": map[string]any{"id": "1700000009000", "messageType": "RichText/Html", "content": "<p>novidade</p>", "from": "8:orgid:bia", "imDisplayName": "Bia Nova"}}
	all["chats"] = append(all["chats"].([]any), chat)
	now, _ := json.Marshal(all)
	p.answer["/api/csa/amer/api/v3/teams/users/me"] = string(now)
	p.mu.Unlock()
	r := &Remote{page: p, write: true}
	tn, err := r.tenant(context.WithValue(context.Background(), openingKey{}, true))
	if err != nil {
		t.Fatal(err)
	}
	again.catchUp(tn)
	close(again.remote.gate)
	select {
	case err := <-loaded:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the conversation never loaded")
	}
	id, ok := again.idOf("19:nova@thread.v2")
	if !ok || w.ConvName(id) == "" {
		t.Error("the new chat isn't there")
	}
	if ms := w.Latest(id, 1); len(ms) != 1 || !strings.Contains(ms[0].Text, "novidade") {
		t.Errorf("its message: %v", ms)
	}
	if !slices.ContainsFunc(w.Latest(dm, 5), func(m2 slack.Message) bool { return strings.Contains(m2.Text, "oi") }) {
		t.Error("the open chat has no messages")
	}
}

func TestResumeRefuses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "list.json")
	for _, raw := range []string{"", "{", `{"Version":99}`, `{"Version":1}`} {
		if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if Resume(path, &Browser{}, true) != nil {
			t.Errorf("resumed from %q", raw)
		}
	}
}

func TestBrowserWaits(t *testing.T) {
	b := NewBrowser(t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := b.call(ctx, "", "x", nil, nil); err != context.DeadlineExceeded {
		t.Errorf("asked a browser that isn't running: %v", err)
	}
}
