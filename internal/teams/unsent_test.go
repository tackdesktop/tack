package teams

import (
	"bytes"
	"context"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// What had no answer when the app closed is a draft in the next run, with its files, and
// where it was going. If Teams has it after all, it isn't.
func TestClosedOnTheWay(t *testing.T) {
	was := lastWords
	lastWords = 300 * time.Millisecond
	t.Cleanup(func() { lastWords = was })
	dir := t.TempDir()
	state, files, key := filepath.Join(dir, "state.json"), filepath.Join(dir, "drafts"), bytes.Repeat([]byte{7}, 32)
	start := func() (*Bridge, *fakePage, func(string, ...string) map[string]any) {
		t.Helper()
		b, p, call := serveRemoteAs(t, true)
		b.Keep(state)
		if err := b.KeepDraftFiles(files, key); err != nil {
			t.Fatal(err)
		}
		return b, p, call
	}
	// send asks for it and doesn't wait: the app closes before it is answered
	send := func(b *Bridge, method string, kv ...string) {
		f := url.Values{"token": {b.Session().Creds().Token}}
		for i := 0; i+1 < len(kv); i += 2 {
			f.Set(kv[i], kv[i+1])
		}
		at := b.Session().FS.URL + "api/" + method
		go func() {
			if res, err := http.PostForm(at, f); err == nil {
				res.Body.Close()
			}
		}()
	}
	var mu sync.Mutex
	var names []string // of what is on its way, as Teams has them
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	stuck := func(_, u, body string, _ bool) (int, string) {
		if !strings.HasSuffix(u, "/messages") || body == "" {
			return 0, ""
		}
		_, rest, _ := strings.Cut(body, `"clientmessageid":"`)
		name, _, _ := strings.Cut(rest, `"`)
		mu.Lock()
		names = append(names, name)
		mu.Unlock()
		<-hold
		return 500, ""
	}
	sent := func(n int) func() bool {
		return func() bool { mu.Lock(); defer mu.Unlock(); return len(names) == n }
	}

	b, p, call := start()
	dm, _ := b.idOf(chatID)
	data := bytes.Repeat([]byte("the notes "), 400)
	toDraft(t, b, call, dm, "notes.txt", "text/plain", "", "see", data)
	d := b.Session().FS.KeptDrafts()[0]
	p.mu.Lock()
	p.hook = stuck
	p.mu.Unlock()
	call("drafts.delete", "draft_id", d.ID, "skip_file_deletion", "true")
	title := `[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"on its way"}]}]}]`
	send(b, "chat.postMessage", "channel", dm, "text", "on its way", "blocks", title, "client_msg_id", "11111111-aaaa")
	eventually(t, "the message on its way", sent(1))
	b.save()
	if n := len(b.Session().FS.KeptDrafts()); n != 0 {
		t.Errorf("a message on its way is %d drafts while the app is open", n)
	}
	began := time.Now()
	b.Close()
	if took := time.Since(began); took < lastWords || took > 20*lastWords {
		t.Errorf("it closed in %v", took)
	}

	b, p, _ = start()
	ds := b.Session().FS.KeptDrafts()
	if len(ds) != 1 || !strings.Contains(string(ds[0].Blocks), "on its way") || !strings.Contains(string(ds[0].Destinations), dm) {
		t.Fatalf("the drafts: %+v", ds)
	}
	b.Close() // Teams didn't answer in this run: it is still in doubt in the next one
	b, p, _ = start()
	if un := b.Session().World.Unsent(); len(un) != 1 || un[0].Channel != dm {
		t.Fatalf("in doubt: %+v", un)
	}
	answer := func(p *fakePage, name string) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.hook = func(method, u, _ string, _ bool) (int, string) {
			if method == "GET" && strings.Contains(u, chatID+"/messages") {
				return 200, `{"messages":[{"id":"1700000009000","clientmessageid":"` + name + `","messagetype":"RichText/Html","content":"<p>x</p>","from":"8:orgid:me"}]}`
			}
			return 0, ""
		}
	}
	answer(p, "another")
	b.unsent(context.Background())
	if len(b.Session().FS.KeptDrafts()) != 1 || len(b.Session().World.Unsent()) != 0 {
		t.Errorf("one that didn't arrive: %+v, in doubt %+v", b.Session().FS.KeptDrafts(), b.Session().World.Unsent())
	}

	// the same with a file, which Teams has: only the answer was lost
	b.Close()
	b, p, call = start()
	for _, d := range b.Session().FS.KeptDrafts() {
		call("drafts.delete", "draft_id", d.ID)
	}
	dm, _ = b.idOf(chatID)
	toDraft(t, b, call, dm, "notes.txt", "text/plain", "", "", data)
	d = b.Session().FS.KeptDrafts()[0]
	p.mu.Lock()
	p.hook = func(method, u, body string, fresh bool) (int, string) {
		switch {
		case strings.HasSuffix(u, "/createUploadSession"):
			return 200, `{"uploadUrl":"https://contoso-my.sharepoint.com/up"}`
		case strings.HasSuffix(u, "/invite"):
			return 200, `{}`
		}
		return stuck(method, u, body, fresh)
	}
	p.mu.Unlock()
	call("drafts.delete", "draft_id", d.ID, "skip_file_deletion", "true")
	send(b, "files.share", "channel", dm, "files", d.FileIDs[0], "client_msg_id", "22222222-bbbb")
	eventually(t, "the file on its way", sent(2))
	b.Close()

	b, p, _ = start()
	ds = b.Session().FS.KeptDrafts()
	if len(ds) != 1 || len(ds[0].FileIDs) != 1 {
		t.Fatalf("the drafts with a file: %+v", ds)
	}
	if f, _ := b.Session().FS.File(ds[0].FileIDs[0]); f.Name != "notes.txt" || !bytes.Equal(f.Data(), data) {
		t.Errorf("its file is %s, of %d bytes", f.Name, len(f.Data()))
	}
	answer(p, names[1])
	b.unsent(context.Background())
	if ds := b.Session().FS.KeptDrafts(); len(ds) != 0 {
		t.Errorf("one that arrived is a draft: %+v", ds)
	}
}
