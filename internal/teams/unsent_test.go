package teams

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/store"
)

// closing is an app that is closed and started again over the same state.
type closing struct {
	*testing.T
	dir, dm string
	b       *Bridge
	p       *fakePage
	call    func(string, ...string) map[string]any
	names   chan string // of what is on its way, as Teams has them
}

func closes(t *testing.T, wait time.Duration) *closing {
	was := lastWords
	lastWords = wait
	t.Cleanup(func() { lastWords = was })
	c := &closing{T: t, dir: t.TempDir(), names: make(chan string, 99)}
	c.start()
	return c
}

func (c *closing) start() {
	c.Helper()
	c.b, c.p, c.call = serveRemoteAs(c.T, true)
	c.b.Keep(filepath.Join(c.dir, "state.json"))
	if err := c.b.KeepDraftFiles(filepath.Join(c.dir, "drafts"), bytes.Repeat([]byte{7}, 32)); err != nil {
		c.Fatal(err)
	}
	c.dm, _ = c.b.idOf(chatID)
}

func (c *closing) again() {
	c.Helper()
	c.b.Close()
	c.start()
}

func (c *closing) hook(f func(method, u, body string) (int, string)) {
	c.p.mu.Lock()
	defer c.p.mu.Unlock()
	c.p.hook = func(method, u, body string, _ bool) (int, string) { return f(method, u, body) }
}

// answers has Teams take each message as then says, which is asked in its own time.
func (c *closing) answers(then func() (int, string)) {
	c.hook(func(_, u, body string) (int, string) {
		switch {
		case strings.HasSuffix(u, "/createUploadSession"):
			return 200, `{"uploadUrl":"https://contoso-my.sharepoint.com/up"}`
		case strings.HasSuffix(u, "/invite"):
			return 200, `{}`
		case !strings.HasSuffix(u, "/messages") || body == "":
			return 0, ""
		}
		_, rest, _ := strings.Cut(body, `"clientmessageid":"`)
		name, _, _ := strings.Cut(rest, `"`)
		c.names <- name
		return then()
	})
}

// stuck has it never say.
func (c *closing) stuck() {
	hold := make(chan struct{})
	c.Cleanup(func() { close(hold) })
	c.answers(func() (int, string) { <-hold; return 500, "" })
}

// post asks for it and doesn't wait: the app may close before it is answered.
func (c *closing) post(method string, kv ...string) {
	f := url.Values{"token": {c.b.Session().Creds().Token}}
	for i := 0; i+1 < len(kv); i += 2 {
		f.Set(kv[i], kv[i+1])
	}
	at := c.b.Session().FS.URL + "api/" + method
	go func() {
		if res, err := http.PostForm(at, f); err == nil {
			res.Body.Close()
		}
	}()
}

// send is post, once it is on its way.
func (c *closing) send(method string, kv ...string) (name string) {
	c.Helper()
	c.post(method, kv...)
	select {
	case name = <-c.names:
	case <-time.After(10 * time.Second):
		c.Fatal("it isn't on its way")
	}
	return name
}

func (c *closing) say(what, id string, more ...string) string {
	c.Helper()
	return c.send("chat.postMessage", append([]string{"channel", c.dm, "text", "x", "blocks", asBlocks(what), "client_msg_id", id}, more...)...)
}

// has has Teams list these messages in the chat, the newest first.
func (c *closing) has(names ...string) {
	c.hook(func(method, u, _ string) (int, string) {
		if method != "GET" || !strings.Contains(u, chatID+"/messages") {
			return 0, ""
		}
		from := 0
		if _, rest, ok := strings.Cut(u, "from="); ok {
			_, _ = fmt.Sscan(rest, &from)
		}
		var ms []string
		for i := from; i < len(names) && i < from+50; i++ {
			ms = append(ms, fmt.Sprintf(`{"id":"%d","clientmessageid":"%s","messagetype":"RichText/Html","content":"<p>x</p>","from":"8:orgid:me"}`, time.Now().Add(-time.Duration(i)*time.Second).UnixMilli(), names[i]))
		}
		older := ""
		if from+50 < len(names) {
			older = fmt.Sprintf(`,"_metadata":{"backwardLink":"https://teams.cloud.microsoft/x?from=%d"}`, from+50)
		}
		return 200, `{"messages":[` + strings.Join(ms, ",") + `]` + older + `}`
	})
}

func (c *closing) drafts() (out []string) {
	for _, d := range c.b.Session().FS.KeptDrafts() {
		if d.DateScheduled == 0 {
			out = append(out, string(d.Blocks)+" to "+string(d.Destinations))
		}
	}
	return out
}

// known has Teams asked, and is what are drafts then. None is before it.
func (c *closing) known() []string {
	c.Helper()
	if ds := c.drafts(); len(ds) > 0 {
		c.Errorf("drafts before Teams was asked: %v", ds)
	}
	c.b.unsent(context.Background())
	if un := c.b.Session().World.Unsent(); len(un) > 0 {
		c.Errorf("still in doubt: %+v", un)
	}
	return c.drafts()
}

func asBlocks(el string) string {
	if !strings.HasPrefix(el, "{") {
		el = `{"type":"text","text":"` + el + `"}`
	}
	return `[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[` + el + `]}]}]`
}

// What had no answer when the app closed is a draft in the next run, with its files and
// where it was going, once Teams says that it doesn't have it.
func TestClosedOnTheWay(t *testing.T) {
	c := closes(t, 300*time.Millisecond)
	data := bytes.Repeat([]byte("the notes "), 400)
	toDraft(t, c.b, c.call, c.dm, "notes.txt", "text/plain", "", "see", data)
	d := c.b.Session().FS.KeptDrafts()[0]
	c.stuck()
	c.call("drafts.delete", "draft_id", d.ID, "skip_file_deletion", "true")
	c.say("on its way", "11111111-aaaa")
	c.b.save()
	if ds := c.drafts(); len(ds) != 0 {
		t.Errorf("a message on its way is a draft while the app is open: %v", ds)
	}
	began := time.Now()
	c.again()
	if took := time.Since(began); took < lastWords || took > 20*lastWords {
		t.Errorf("it closed in %v", took)
	}
	c.again() // Teams didn't answer in this run: it is still in doubt in the next one
	if un := c.b.Session().World.Unsent(); len(un) != 1 || un[0].Channel != c.dm {
		t.Fatalf("in doubt: %+v", un)
	}
	c.has("another")
	if ds := c.known(); len(ds) != 1 || !strings.Contains(ds[0], "on its way") || !strings.Contains(ds[0], c.dm) {
		t.Errorf("one that didn't arrive: %v", ds)
	}
	c.again()
	if ds := c.drafts(); len(ds) != 1 { // a draft as any other now
		t.Errorf("in the run after it: %v", ds)
	}

	// with a file
	for _, arrived := range []bool{false, true} {
		for _, d := range c.b.Session().FS.KeptDrafts() {
			c.call("drafts.delete", "draft_id", d.ID)
		}
		toDraft(t, c.b, c.call, c.dm, "notes.txt", "text/plain", "", "", data)
		d = c.b.Session().FS.KeptDrafts()[0]
		c.stuck()
		c.call("drafts.delete", "draft_id", d.ID, "skip_file_deletion", "true")
		name := c.send("files.share", "channel", c.dm, "files", d.FileIDs[0], "client_msg_id", fmt.Sprint("22222222-", arrived))
		c.again()
		if !arrived {
			name = "another"
		}
		c.has(name)
		ds := c.known()
		if arrived {
			if len(ds) != 0 {
				t.Errorf("one that arrived is a draft: %v", ds)
			}
			continue
		}
		all := c.b.Session().FS.KeptDrafts()
		if len(all) != 1 || len(all[0].FileIDs) != 1 {
			t.Fatalf("the drafts with a file: %+v", all)
		}
		if f, _ := c.b.Session().FS.File(all[0].FileIDs[0]); f.Name != "notes.txt" || !bytes.Equal(f.Data(), data) {
			t.Errorf("its file is %s, of %d bytes", f.Name, len(f.Data()))
		}
	}
}

// What has no words is a message too.
func TestClosedWithNoWords(t *testing.T) {
	for _, el := range []string{`{"type":"link","url":"https://example.com/a"}`, `{"type":"user","user_id":"U0SELF0001"}`, `{"type":"emoji","name":"thumbsup"}`} {
		c := closes(t, 20*time.Millisecond)
		c.stuck()
		c.say(el, "nowords-1")
		c.again()
		c.has()
		if ds := c.known(); len(ds) != 1 || !strings.Contains(ds[0], el) {
			t.Errorf("%s is lost: %v", el, ds)
		}
	}
}

// What Teams refuses while the app closes has nobody to put it back in the field.
func TestRefusedAsItCloses(t *testing.T) {
	c := closes(t, 5*time.Second)
	c.answers(func() (int, string) { time.Sleep(200 * time.Millisecond); return 503, "null" })
	c.say("it matters", "refused-1")
	began := time.Now()
	c.again()
	if took := time.Since(began); took > 3*time.Second {
		t.Errorf("it waited %v for what had an answer", took)
	}
	c.has()
	if ds := c.known(); len(ds) != 1 || !strings.Contains(ds[0], "it matters") {
		t.Errorf("drafts: %v", ds)
	}
}

// client is the app's own, over the workspace.
func (c *closing) client() *core.App {
	c.Helper()
	client, err := c.b.Session().NewClient()
	if err != nil {
		c.Fatal(err)
	}
	svc := core.New(client, store.New(c.TempDir()))
	svc.NotSlack = true
	c.Cleanup(svc.Shutdown)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := svc.Boot(ctx); err != nil {
		c.Fatal(err)
	}
	c.b.Session().World.SetQueue(func() (out []demo.Queued) {
		for _, o := range svc.Queued() {
			out = append(out, demo.Queued{Channel: o.Channel, Thread: o.ThreadTS, Text: o.Text, ID: o.ClientMsgID, Blocks: o.Blocks, At: o.At, Failed: o.Failed, Back: o.Back, Written: o.Written})
		}
		return out
	})
	return svc
}

// sends sends words in the client, each its own message, and waits for no answer.
func (c *closing) sends(svc *core.App, words ...string) {
	c.Helper()
	for _, s := range words {
		n := len(svc.Queued())
		go func() {
			_, _ = svc.Send(context.Background(), core.SendOpts{Channel: c.dm, Text: s, Blocks: json.RawMessage(asField(s, "sent")), ClientMsgID: "id-" + s})
		}()
		eventually(c.T, s, func() bool { return len(svc.Queued()) > n })
	}
}

// asField are blocks as the field makes them: with a name that is another each time.
func asField(words, id string) string {
	return strings.Replace(asBlocks(words), `"type":"rich_text",`, `"type":"rich_text","block_id":"`+id+`",`, 1)
}

func (c *closing) writes(words string) {
	c.Helper()
	if r := c.call("drafts.create", "client_msg_id", "m-"+words, "blocks", asField(words, "field"), "file_ids", "[]", "destinations", `[{"channel_id":"`+c.dm+`"}]`); r["ok"] != true {
		c.Fatal(r)
	}
}

func failed(svc *core.App) (n int) {
	for _, q := range svc.Queued() {
		if q.Failed {
			n++
		}
	}
	return n
}

// are reports whether the drafts are of these words, one each.
func are(drafts []string, words ...string) bool {
	return len(drafts) == len(words) && !slices.ContainsFunc(words, func(w string) bool {
		return !slices.ContainsFunc(drafts, func(d string) bool { return strings.Contains(d, `"text":"`+w+`"`) })
	})
}

// What was refused is in the list, and where it was written if there was room. It is one
// draft, and only while it didn't go.
func TestRefusedBeforeItCloses(t *testing.T) {
	yes := func() (int, string) { return 201, `{"OriginalArrivalTime":1700000009000}` }
	for name, c := range map[string]struct {
		then func(c *closing, svc *core.App)
		want []string
	}{
		"put back": {func(c *closing, svc *core.App) {
			c.writes("one")
			svc.PutBack("id-one", nil, nil)
		}, []string{"one", "two"}},
		"put back and changed": {func(c *closing, svc *core.App) {
			c.writes("one and more")
			svc.PutBack("id-one", nil, nil)
		}, []string{"one and more", "two"}},
		"put back, and not a draft yet": {func(_ *closing, svc *core.App) { svc.PutBack("id-one", nil, nil) }, []string{"one", "two"}},
		"put back and taken out":        {func(_ *closing, svc *core.App) { svc.PutBack("id-one", nil, nil) }, []string{"one", "two"}},
		"put back and written over": {func(c *closing, svc *core.App) {
			svc.PutBack("id-one", nil, nil)
			c.writes("another thing")
		}, []string{"one", "two", "another thing"}},
		"put back and written over with its letters": {func(c *closing, svc *core.App) {
			svc.PutBack("id-one", nil, nil)
			c.writes("none of this")
		}, []string{"one", "two", "none of this"}},
		"put back, in a thread's field": {func(c *closing, svc *core.App) {
			svc.PutBack("id-one", nil, nil)
			if r := c.call("drafts.create", "client_msg_id", "m", "blocks", asField("one more", "field"), "file_ids", "[]", "destinations", `[{"channel_id":"`+c.dm+`","thread_ts":"1700000000.000100"}]`); r["ok"] != true {
				c.Fatal(r)
			}
		}, []string{"one", "two", "one more"}},
		"put back, and refused in another message": {func(c *closing, svc *core.App) {
			svc.PutBack("id-one", nil, nil)
			c.sends(svc, "one more")
			eventually(c.T, "refused", func() bool { return failed(svc) == 3 })
		}, []string{"two", "one more"}},
		"put back both times": {func(c *closing, svc *core.App) {
			svc.PutBack("id-one", nil, nil)
			c.sends(svc, "one more")
			eventually(c.T, "refused", func() bool { return failed(svc) == 3 })
			svc.PutBack("id-one more", nil, nil)
		}, []string{"two", "one more"}},
		"put back both times, and the last is in the field": {func(c *closing, svc *core.App) {
			svc.PutBack("id-one", nil, nil)
			c.sends(svc, "one more")
			eventually(c.T, "refused", func() bool { return failed(svc) == 3 })
			svc.PutBack("id-one more", nil, nil)
			c.writes("one more and more")
		}, []string{"two", "one more and more"}},
		"put back, and another thing went": {func(c *closing, svc *core.App) {
			svc.PutBack("id-one", nil, nil)
			c.answers(yes)
			if _, err := svc.Send(context.Background(), core.SendOpts{Channel: c.dm, Text: "none of this", Blocks: json.RawMessage(asField("none of this", "x"))}); err != nil {
				c.Error(err)
			}
		}, []string{"one", "two"}},
		"with something else in the field": {func(c *closing, svc *core.App) { c.writes("another thing") }, []string{"one", "two", "another thing"}},
		"with no time":                     {func(*closing, *core.App) {}, []string{"one", "two"}},
		"sent again from the list": {func(c *closing, svc *core.App) {
			c.answers(yes)
			if _, err := svc.Resend(context.Background(), c.dm, "id-one"); err != nil {
				c.Error(err)
			}
		}, []string{"two"}},
		"refused again from the list": {func(c *closing, svc *core.App) {
			c.writes("one and more")
			svc.PutBack("id-one", nil, nil)
			for range 2 {
				if _, err := svc.Resend(context.Background(), c.dm, "id-one"); err == nil {
					c.Error("it went")
				}
			}
		}, []string{"one and more", "two"}},
		"put back and sent from the field": {func(c *closing, svc *core.App) {
			svc.PutBack("id-one", nil, nil)
			c.answers(yes)
			if _, err := svc.Send(context.Background(), core.SendOpts{Channel: c.dm, Text: "one, now", Blocks: json.RawMessage(asField("one, now", "again"))}); err != nil {
				c.Error(err)
			}
		}, []string{"two"}},
		"given up": {func(c *closing, svc *core.App) {
			svc.DiscardPending(c.dm, "id-one")
			svc.DiscardPending(c.dm, "id-two")
		}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			cl := closes(t, 50*time.Millisecond)
			svc := cl.client()
			cl.answers(func() (int, string) { return 400, "null" })
			cl.sends(svc, "one", "two")
			eventually(t, "both refused", func() bool { return failed(svc) == 2 })
			c.then(cl, svc)
			cl.again()
			cl.has()
			cl.b.unsent(context.Background())
			if ds := cl.drafts(); !are(ds, c.want...) {
				t.Errorf("drafts %v, want %v", ds, c.want)
			}
		})
	}
}

// One that is in the field is sent again from the list, and arrives when the field isn't
// drawn anymore: it isn't a draft in the next run. What is written there after it arrived is.
func TestRetryArrivesAsItCloses(t *testing.T) {
	for name, c := range map[string]struct {
		field string
		after bool
		want  []string
	}{
		"as it was":         {"one", false, nil},
		"as it was typed":   {"@one", false, nil},
		"with more":         {"one and more", false, []string{"one and more"}},
		"written once more": {"one", true, []string{"one"}},
	} {
		t.Run(name, func(t *testing.T) {
			cl := closes(t, 3*time.Second)
			svc := cl.client()
			cl.answers(func() (int, string) { return 400, "null" })
			cl.sends(svc, "one")
			eventually(t, "refused", func() bool { return failed(svc) == 1 })
			told := make(chan bool, 1)
			svc.PutBack("id-one", json.RawMessage(asField("@one", "x")), func() { told <- true })
			if !c.after {
				cl.writes(c.field)
			}
			<-cl.names
			cl.answers(func() (int, string) {
				time.Sleep(300 * time.Millisecond)
				return 201, `{"OriginalArrivalTime":1700000009000}`
			})
			res := make(chan error, 1)
			go func() { _, err := svc.Resend(context.Background(), cl.dm, "id-one"); res <- err }()
			name := <-cl.names
			if c.after {
				if err := <-res; err != nil {
					t.Fatal(err)
				}
				time.Sleep(5 * time.Millisecond)
				cl.writes(c.field)
			}
			cl.again()
			if !<-told {
				t.Error("the field wasn't told")
			}
			cl.has(name)
			cl.b.unsent(context.Background())
			if ds := cl.drafts(); !are(ds, c.want...) {
				t.Errorf("drafts %v, want %v", ds, c.want)
			}
		})
	}
}

// Teams may have one that it said it refused: in the field again or not, it is asked.
func TestRefusedAndArrived(t *testing.T) {
	c := closes(t, 9*time.Second)
	svc := c.client()
	c.answers(func() (int, string) { return 400, "null" })
	c.sends(svc, "one", "two")
	eventually(t, "both refused", func() bool { return failed(svc) == 2 })
	c.writes("one")
	svc.PutBack("id-one", nil, nil)
	began := time.Now()
	c.again()
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("closing waited %v for what was refused already", took)
	}
	c.has(<-c.names, <-c.names)
	if ds := c.known(); len(ds) != 0 {
		t.Errorf("Teams has them: %v", ds)
	}
}

// One is refused as the app closes, and the one behind it goes.
func TestRefusedThenTaken(t *testing.T) {
	c := closes(t, 5*time.Second)
	svc := c.client()
	n := 0
	c.answers(func() (int, string) { // one at a time
		if n++; n == 1 {
			return 400, "null"
		}
		return 201, `{"OriginalArrivalTime":1700000009000}`
	})
	hold := make(chan struct{})
	was := c.p.hook
	c.hook(func(method, u, body string) (int, string) {
		if strings.HasSuffix(u, "/messages") && body != "" {
			<-hold
		}
		return was(method, u, body, false)
	})
	c.sends(svc, "one", "two")
	time.AfterFunc(200*time.Millisecond, func() { close(hold) })
	c.again()
	if n != 2 {
		t.Fatalf("%d went to Teams", n)
	}
	c.has()
	if ds := c.known(); !are(ds, "one") {
		t.Errorf("drafts: %v", ds)
	}
}

// The client sends one at a time: those after one that hangs never leave it.
func TestClosedWithAQueue(t *testing.T) {
	c := closes(t, 300*time.Millisecond)
	svc := c.client()
	c.stuck()
	c.sends(svc, "the first", "the second", "the third")
	<-c.names
	c.again()
	c.has()
	ds := c.known()
	if !are(ds, "the first", "the second", "the third") || !strings.Contains(ds[0], "the first") || !strings.Contains(ds[2], "the third") {
		t.Errorf("drafts: %v", ds)
	}
}

// A file that isn't in the workspace yet, when the app closes, has the time to be.
func TestClosedBeforeTheFileIsThere(t *testing.T) {
	c := closes(t, 5*time.Second)
	svc := c.client()
	c.answers(func() (int, string) { return 400, "null" })
	toDraft(t, c.b, c.call, c.dm, "notes.txt", "text/plain", "", "", []byte("the notes")) // it is there, and the client isn't told yet
	d := c.b.Session().FS.KeptDrafts()[0]
	c.call("drafts.delete", "draft_id", d.ID, "skip_file_deletion", "true")
	pf := core.NewPendingFile("notes.txt", "notes.txt", []byte("the notes"))
	go func() {
		_, _ = svc.Upload(context.Background(), core.UploadOpts{Channel: c.dm, Blocks: json.RawMessage(asBlocks("see this")), Comment: "see this", Pending: []*core.PendingFile{pf}})
	}()
	eventually(t, "it in the list", func() bool { return len(svc.Queued()) == 1 })
	time.AfterFunc(200*time.Millisecond, func() { pf.Finish(core.PreparedUpload{ID: d.FileIDs[0], Name: "notes.txt", Title: "notes.txt"}, nil) })
	c.again()
	c.has()
	if ds := c.known(); len(ds) != 1 || !strings.Contains(ds[0], "see this") {
		t.Errorf("drafts: %v", ds)
	}
}

// If it isn't there in that time, what was written with it is kept.
func TestClosedWithoutTheFile(t *testing.T) {
	c := closes(t, 50*time.Millisecond)
	svc := c.client()
	pf := core.NewPendingFile("notes.txt", "notes.txt", []byte("the notes"))
	go func() {
		_, _ = svc.Upload(context.Background(), core.UploadOpts{Channel: c.dm, Blocks: json.RawMessage(asBlocks("see this")), Comment: "see this", Pending: []*core.PendingFile{pf}})
	}()
	eventually(t, "it in the list", func() bool { return len(svc.Queued()) == 1 })
	c.again()
	c.has()
	if ds := c.known(); !are(ds, "see this") {
		t.Errorf("drafts: %v", ds)
	}
}

// Turning the keeping of messages off and on leaves the file of one in doubt where it is.
func TestHeldFileWhileKeepingChanges(t *testing.T) {
	c := closes(t, 50*time.Millisecond)
	toDraft(t, c.b, c.call, c.dm, "notes.txt", "text/plain", "", "", []byte("the notes"))
	d := c.b.Session().FS.KeptDrafts()[0]
	c.stuck()
	c.call("drafts.delete", "draft_id", d.ID, "skip_file_deletion", "true")
	c.send("files.share", "channel", c.dm, "files", d.FileIDs[0], "client_msg_id", "h-1")
	c.again()
	dir := filepath.Join(c.dir, "drafts")
	for _, key := range [][]byte{nil, bytes.Repeat([]byte{7}, 32)} {
		if err := c.b.KeepDraftFiles(dir, key); err != nil {
			t.Fatal(err)
		}
	}
	c.again()
	if n := len(c.b.Session().World.Unsent()); n != 1 {
		t.Errorf("%d in doubt in the next run", n)
	}
}

// Teams has to say it: what it couldn't answer is asked again, and it is looked for as far
// back as it may be.
func TestDoubtOfWhatWasSent(t *testing.T) {
	c := closes(t, 20*time.Millisecond)
	c.stuck()
	name := c.say("did it arrive?", "doubt-1")
	c.again()
	for _, status := range []int{429, 500, 503} {
		c.hook(func(method, u, _ string) (int, string) {
			if method == "GET" && strings.Contains(u, chatID+"/messages") {
				return status, "null"
			}
			return 0, ""
		})
		c.b.unsent(context.Background())
		if un, ds := c.b.Session().World.Unsent(), c.drafts(); len(un) != 1 || len(ds) != 0 {
			t.Errorf("after %d: in doubt %+v, drafts %v", status, un, ds)
		}
	}
	names := slices.Repeat([]string{"1"}, 130)
	c.has(append(names, name, "2")...)
	if ds := c.known(); len(ds) != 0 {
		t.Errorf("Teams has it, with many after it: %v", ds)
	}

	c.stuck()
	c.say("nobody is there", "doubt-2")
	c.again()
	c.hook(func(method, u, _ string) (int, string) {
		if method == "GET" && strings.Contains(u, chatID+"/messages") {
			return 404, "null"
		}
		return 0, ""
	})
	if ds := c.known(); len(ds) != 1 {
		t.Errorf("where nothing can be read: %v", ds)
	}
}

// A reply is looked for among the replies.
func TestClosedInAThread(t *testing.T) {
	for _, arrived := range []bool{true, false} {
		c := closes(t, 20*time.Millisecond)
		ch, _ := c.b.idOf(teamID)
		c.stuck()
		name := c.say("in the thread", "thread-1", "channel", ch, "thread_ts", "1700000004.000000", "reply_broadcast", "true")
		c.again()
		c.hook(func(method, u, _ string) (int, string) {
			if method != "GET" || !strings.Contains(u, teamID) || !strings.Contains(u, "/messages") {
				return 0, ""
			}
			if strings.Contains(u, "messageid=1700000004000") != arrived {
				return 200, `{"messages":[]}`
			}
			return 200, `{"messages":[{"id":"1700000009000","clientmessageid":"` + name + `","messagetype":"RichText/Html","content":"<p>x</p>","from":"8:orgid:me"}]}`
		})
		switch ds := c.known(); {
		case arrived && len(ds) != 0:
			t.Errorf("one that arrived in a thread: %v", ds)
		case !arrived && (len(ds) != 1 || !strings.Contains(ds[0], `"thread_ts":"1700000004.000000"`) || !strings.Contains(ds[0], `"broadcast":true`)):
			t.Errorf("one that isn't in the thread: %v", ds)
		}
	}
}

// A draft sent from the Drafts page is there until it is sent, and the words of one that
// is scheduled may be sent now too.
func TestClosedWithTheSameWords(t *testing.T) {
	c := closes(t, 20*time.Millisecond)
	c.call("drafts.create", "client_msg_id", "m-1", "blocks", asBlocks("good morning"), "file_ids", "[]", "destinations", `[{"channel_id":"`+c.dm+`"}]`)
	c.stuck()
	name := c.say("good morning", "same-1")
	c.again()
	c.has(name)
	if ds := c.known(); len(ds) != 0 {
		t.Errorf("sent from the Drafts page: %v", ds)
	}

	c.b.Session().World.AddScheduled(c.dm, "", slack.Message{Blocks: json.RawMessage(asBlocks("good morning"))}, time.Now().Add(20*time.Hour))
	c.stuck()
	c.say("good morning", "same-2")
	c.again()
	c.has()
	if ds := c.known(); len(ds) != 1 {
		t.Errorf("with the words of a scheduled one: %v", ds)
	}
}

// What was written before is safe even if the app doesn't live through the wait.
func TestSavedBeforeTheWait(t *testing.T) {
	c := closes(t, 2*time.Second)
	c.call("drafts.create", "client_msg_id", "m-1", "blocks", asBlocks("another draft"), "file_ids", "[]", "destinations", `[{"channel_id":"`+c.dm+`"}]`)
	c.stuck()
	c.say("on its way", "saved-1")
	done := make(chan struct{})
	go func() { c.b.Close(); close(done) }()
	eventually(t, "the state, in the middle of the wait", func() bool {
		raw, _ := os.ReadFile(filepath.Join(c.dir, "state.json"))
		return strings.Contains(string(raw), "another draft") && strings.Contains(string(raw), "on its way")
	})
	select {
	case <-done:
		t.Error("it didn't wait")
	default:
	}
	<-done
}

// A chat that only began here isn't anywhere in the next run: what was written there is for
// the people.
func TestClosedInAChatNobodyMade(t *testing.T) {
	c := closes(t, 20*time.Millisecond)
	ana, bia := c.b.userID("8:orgid:ana"), c.b.userID("8:orgid:bia")
	c.b.umu.Lock()
	c.b.users[bia] = User{MRI: "8:orgid:bia", Name: "Bia"}
	c.b.umu.Unlock()
	c.b.sess.World.PutUser(c.b.user(User{MRI: "8:orgid:bia", Name: "Bia"}))
	r := c.call("conversations.open", "users", ana+","+bia)
	made, _ := r["channel"].(map[string]any)
	ch, _ := made["id"].(string)
	if ch == "" {
		t.Fatal(r)
	}
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	asked := make(chan struct{}, 9)
	c.hook(func(method, u, _ string) (int, string) {
		if method == "POST" && strings.HasSuffix(u, "/v1/threads") {
			asked <- struct{}{}
			<-hold
			return 500, "null"
		}
		return 0, ""
	})
	c.post("chat.postMessage", "channel", ch, "text", "x", "blocks", asBlocks("shall we?"), "client_msg_id", "new-1")
	<-asked
	c.again()
	if ds := c.known(); len(ds) != 1 || !strings.Contains(ds[0], "user_ids") || !strings.Contains(ds[0], ana) || !strings.Contains(ds[0], bia) {
		t.Errorf("drafts: %v", ds)
	}
}

// One that was made in that run is Teams' by another name in the next.
func TestClosedInAGroupThatWasMade(t *testing.T) {
	c := closes(t, 20*time.Millisecond)
	ana, bia := c.b.userID("8:orgid:ana"), c.b.userID("8:orgid:bia")
	meet := func() {
		c.b.umu.Lock()
		c.b.users[bia] = User{MRI: "8:orgid:bia", Name: "Bia"}
		c.b.umu.Unlock()
		c.b.sess.World.PutUser(c.b.user(User{MRI: "8:orgid:bia", Name: "Bia"}))
	}
	meet()
	made, _ := c.call("conversations.open", "users", ana+","+bia)["channel"].(map[string]any)
	ch, _ := made["id"].(string)
	first := true
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	c.hook(func(method, u, body string) (int, string) {
		switch {
		case method == "POST" && strings.HasSuffix(u, "/v1/threads"):
			return 201, `{"id":"19:new@thread.v2"}`
		case method == "POST" && strings.HasSuffix(u, "/messages"):
			if first {
				first = false
				return 201, `{"OriginalArrivalTime":1700000009000}`
			}
			_, rest, _ := strings.Cut(body, `"clientmessageid":"`)
			name, _, _ := strings.Cut(rest, `"`)
			c.names <- name
			<-hold
			return 500, "null"
		}
		return 0, ""
	})
	if r := c.call("chat.postMessage", "channel", ch, "text", "x", "blocks", asBlocks("one"), "client_msg_id", "g-1"); r["ok"] != true {
		t.Fatal(r)
	}
	name := c.send("chat.postMessage", "channel", ch, "text", "x", "blocks", asBlocks("two"), "client_msg_id", "g-2")
	c.again()
	meet()
	c.b.sess.World.AddConv(c.b.conversation(Chat{ID: "19:new@thread.v2", Members: []string{c.b.tenant.Self, "8:orgid:ana", "8:orgid:bia"}, Open: true}), "")
	c.hook(func(method, u, _ string) (int, string) {
		if method == "GET" && strings.Contains(u, "19:new@thread.v2/messages") {
			return 200, `{"messages":[{"id":"1700000009000","clientmessageid":"` + name + `","messagetype":"RichText/Html","content":"<p>x</p>","from":"8:orgid:me"}]}`
		}
		return 0, ""
	})
	if ds := c.known(); len(ds) != 0 {
		t.Errorf("Teams has it: %v", ds)
	}
}
