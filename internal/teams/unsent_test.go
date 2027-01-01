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

// What was refused before is where it was written: a draft, if the client had the time for
// it. It isn't another one.
func TestRefusedBeforeItCloses(t *testing.T) {
	for name, then := range map[string]func(c *closing){
		"put back": func(c *closing) {
			c.call("drafts.create", "client_msg_id", "m-1", "blocks", asBlocks("again"), "file_ids", "[]", "destinations", `[{"channel_id":"`+c.dm+`"}]`)
		},
		"and changed": func(c *closing) {
			c.call("drafts.create", "client_msg_id", "m-1", "blocks", asBlocks("again and better"), "file_ids", "[]", "destinations", `[{"channel_id":"`+c.dm+`"}]`)
		},
		"with no time": func(*closing) {},
		"sent again": func(c *closing) {
			c.answers(func() (int, string) { return 201, `{"OriginalArrivalTime":1700000009000}` })
			c.call("chat.postMessage", "channel", c.dm, "text", "x", "blocks", asBlocks("again"), "client_msg_id", "refused-3")
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := closes(t, 20*time.Millisecond)
			c.answers(func() (int, string) { return 503, "null" })
			if r := c.call("chat.postMessage", "channel", c.dm, "text", "x", "blocks", asBlocks("again"), "client_msg_id", "refused-2"); r["ok"] == true {
				t.Fatal("it went out")
			}
			time.Sleep(5 * time.Millisecond)
			then(c)
			c.again()
			c.has()
			c.b.unsent(context.Background())
			want := map[string]int{"sent again": 0}
			n, one := want[name]
			if !one {
				n = 1
			}
			ds := c.drafts()
			if len(ds) != n || name == "and changed" && !strings.Contains(ds[0], "better") {
				t.Errorf("drafts: %v", ds)
			}
		})
	}
}

// The client sends one at a time: those after one that hangs never leave it.
func TestClosedWithAQueue(t *testing.T) {
	c := closes(t, 300*time.Millisecond)
	client, err := c.b.Session().NewClient()
	if err != nil {
		t.Fatal(err)
	}
	svc := core.New(client, store.New(t.TempDir()))
	svc.NotSlack = true
	t.Cleanup(svc.Shutdown)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := svc.Boot(ctx); err != nil {
		t.Fatal(err)
	}
	c.b.Session().World.SetQueue(func() (out []demo.Queued) {
		for _, o := range svc.Queued() {
			out = append(out, demo.Queued{Channel: o.Channel, Thread: o.ThreadTS, Text: o.Text, ID: o.ClientMsgID, Blocks: o.Blocks})
		}
		return out
	})
	c.stuck()
	for i, s := range []string{"the first", "the second", "the third"} {
		go func() {
			_, _ = svc.Send(context.Background(), core.SendOpts{Channel: c.dm, Text: s, Blocks: json.RawMessage(asBlocks(s))})
		}()
		eventually(t, s, func() bool { return len(svc.Queued()) == i+1 })
	}
	<-c.names
	c.again()
	c.has()
	ds := c.known()
	if len(ds) != 3 || !strings.Contains(ds[0], "the first") || !strings.Contains(ds[2], "the third") {
		t.Errorf("drafts: %v", ds)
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
