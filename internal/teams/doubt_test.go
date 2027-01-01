package teams

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/slack"
)

// A gateway that gives up may have delivered the message: sending again looks
// for it first. A refusal is an answer.
func TestResendAfterAGatewayError(t *testing.T) {
	for status, posts := range map[int]int32{504: 1, 403: 2} {
		for _, kind := range []string{"message", "file", "urgent"} {
			b, p, _ := serveRemoteAs(t, true)
			ch, _ := b.idOf(chatID)
			var sent atomic.Int32
			stored := ""
			p.mu.Lock()
			p.hook = func(method, url, body string, _ bool) (int, string) {
				switch {
				case method == "POST" && strings.HasSuffix(url, "/messages"):
					var m struct {
						ID string `json:"clientmessageid"`
					}
					_ = json.Unmarshal([]byte(body), &m)
					if sent.Add(1) == 1 {
						stored = m.ID
						return status, `null`
					}
					return 201, `{"OriginalArrivalTime":1700000009000}`
				case method == "GET" && strings.Contains(url, chatID+"/messages") && stored != "" && status == 504:
					return 200, `{"messages":[{"id":"1700000009000","clientmessageid":"` + stored + `","messagetype":"RichText/Html","content":"<p>x</p>","from":"8:orgid:me"}]}`
				}
				return 0, ""
			}
			p.mu.Unlock()
			send := func() error {
				var err error
				switch m := (slack.Message{Text: "x", ClientMsgID: "one"}); kind {
				case "message":
					_, err = b.Send(ch, m)
				case "file":
					_, _, err = b.Share(ch, m, nil)
				default:
					err = b.command("/urgent", ch, slack.Message{Text: "x", ClientMsgID: time.Now().String()})
				}
				return err
			}
			if err := send(); err == nil {
				t.Fatalf("%s, %d: the first try passed", kind, status)
			}
			if status == 504 && kind != "urgent" { // what comes meanwhile is the client's own, which it shows as failed
				if err := b.bring(context.Background(), ch, chatID, nil); err != nil {
					t.Fatal(err)
				}
				if m, ok := b.Session().World.Message(ch, "1700000009.000000"); !ok || m.ClientMsgID != "one" {
					t.Errorf("%s: it came (%v) as %q", kind, ok, m.ClientMsgID)
				}
			}
			if err := send(); err != nil {
				t.Errorf("%s, %d: %v", kind, status, err)
			}
			if n := sent.Load(); n != posts {
				t.Errorf("%s after %d: posted %d times, want %d", kind, status, n, posts)
			}
		}
	}
}

// One message Teams refuses doesn't hold the changes of the others, and one
// that couldn't be read now is asked for again.
func TestChangesDontWaitForARefusedOne(t *testing.T) {
	b, p, _ := serveRemote(t)
	ch, _ := b.idOf(chatID)
	ctx := context.Background()
	b.load(ch, false)
	var had []string
	for _, id := range []string{"1700000001000", "1700000002000"} {
		if ts, _ := slackTS(id); b.Session().World.Has(ch, ts) {
			had = append(had, id)
		}
	}
	if len(had) != 2 {
		t.Fatalf("loaded %v", had)
	}
	st := b.state(ch)
	st.mu.Lock()
	st.just = nil
	st.mu.Unlock()
	status := 403
	read := 0
	p.mu.Lock()
	p.hook = func(_, url, _ string, _ bool) (int, string) {
		switch {
		case strings.Contains(url, "/messages/"+had[0]):
			return status, `null`
		case strings.Contains(url, "/messages/"+had[1]):
			read++
			return 200, `{"id":"` + had[1] + `","messagetype":"Text","content":"mudou","from":"8:orgid:ana"}`
		}
		return 0, ""
	}
	p.mu.Unlock()
	if left, err := b.changed(ctx, ch, chatID, had); err != nil || len(left) != 0 || read != 1 {
		t.Errorf("refused: left %v, %v, the other read %d times", left, err, read)
	}
	status = 503
	if left, err := b.changed(ctx, ch, chatID, had); err == nil || !slices.Equal(left, had[:1]) || read != 2 {
		t.Errorf("in trouble: left %v, %v, the other read %d times", left, err, read)
	}
}

// An edit right after a message that came before its conversation was opened
// isn't taken for the message itself.
func TestChangeAfterAnEmptyRead(t *testing.T) {
	b, p, _ := serveRemote(t)
	ch, _ := b.idOf(chatID)
	b.load(ch, false)
	st := b.state(ch)
	st.mu.Lock()
	st.just = []string{"1700000001000"}
	st.mu.Unlock()
	p.set("conversations/"+chatID+"/messages", `{"messages":[]}`)
	if err := b.bring(context.Background(), ch, chatID, nil); err != nil {
		t.Fatal(err)
	}
	if len(st.just) != 0 {
		t.Errorf("still just read: %v", st.just)
	}
}

// The mark of a conversation left unread goes even when the first try fails.
func TestUnreadMarkIsClearedAgain(t *testing.T) {
	defer func(d time.Duration) { readRest = d }(readRest)
	readRest = time.Millisecond
	b, p, _ := serveRemoteAs(t, true)
	ch, _ := b.idOf(chatID)
	ts, _ := slackTS("1700000001000")
	b.mu.Lock()
	b.own.marks[ch] = "1700000001000;1700000001000;1700000001000"
	_, back := marked(b.own.marks[ch])
	b.mu.Unlock()
	if !back {
		t.Fatal("not a mark")
	}
	var reads, marks atomic.Int32
	done := make(chan bool, 1)
	p.mu.Lock()
	p.hook = func(method, url, _ string, _ bool) (int, string) {
		switch {
		case method != "PUT":
			return 0, ""
		case strings.Contains(url, "consumptionhorizon&") || strings.HasSuffix(url, "name=consumptionhorizon"):
			reads.Add(1)
		default:
			if marks.Add(1) == 1 {
				return 503, `null`
			}
			done <- true
		}
		return 200, `{}`
	}
	p.mu.Unlock()
	b.Read(ch, ts)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("%d reads, %d marks", reads.Load(), marks.Load())
	}
	if reads.Load() != 1 {
		t.Errorf("told how far %d times", reads.Load())
	}
}

// Requests refused together share one new token.
func TestRefusedTogether(t *testing.T) {
	r := &Remote{}
	ctx := context.Background()
	begun := time.Now()
	again, first := r.renew(ctx, audCSA, begun)
	if !again || first == nil {
		t.Fatal("no new token")
	}
	got := make(chan bool)
	go func() {
		again, mine := r.renew(ctx, audCSA, begun)
		got <- again && mine == nil
	}()
	select {
	case <-got:
		t.Fatal("went before the token came")
	case <-time.After(20 * time.Millisecond):
	}
	close(first.done)
	if !<-got {
		t.Error("the other request isn't sent again")
	}
	if again, _ := r.renew(ctx, audCSA, time.Now()); again {
		t.Error("a new token again so soon")
	}
}

// Each account finds its own drafts and settings, whoever came in between.
func TestSettingsOfTwoAccounts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	as := func(self string) (*Bridge, bool) {
		b := New(Fixture(time.Now()), func(string, string, any) {})
		ln, err := Listen()
		if err != nil {
			t.Fatal(err)
		}
		if err := b.Serve(ln); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(b.Close)
		b.tenant.Self = self
		return b, b.Keep(path)
	}
	setting := func(b *Bridge) string {
		raw, err := b.sess.World.State("x")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "da-ana") {
			return "ana"
		}
		return ""
	}
	ana, _ := as("8:orgid:ana")
	ana.sess.World.SetPrefs(map[string]any{"emoji_use": "da-ana"})
	ana.save()
	rui, others := as("8:orgid:rui")
	if !others || setting(rui) != "" {
		t.Errorf("others %v, has %q", others, setting(rui))
	}
	rui.save()
	if again, others := as("8:orgid:ana"); !others || setting(again) != "ana" {
		t.Errorf("back: others %v, has %q", others, setting(again))
	} else {
		again.save()
	}
	if _, others := as("8:orgid:ana"); others {
		t.Error("her own file is taken for another's")
	}
	if _, err := os.Stat(OwnState(path, "8:orgid:rui")); err != nil {
		t.Error(err)
	}
}

// A change of the sections that was made isn't told as failed when only
// reading it back fails.
func TestSectionChangeUnseen(t *testing.T) {
	defer func(d time.Duration) { rereadRest = d }(rereadRest)
	rereadRest = time.Millisecond
	b, p, _ := serveRemoteAs(t, true)
	ch, _ := b.idOf(chatID)
	written := false
	list := `{"conversationFolders":[{"id":"t~u~Favorites","name":"Favorites","folderType":"Favorites","version":1,"conversationFolderItems":[]}],"conversationFolderOrder":[],"folderHierarchyVersion":7}`
	p.mu.Lock()
	p.hook = func(method, url, _ string, _ bool) (int, string) {
		if !strings.Contains(url, "conversationFolders") {
			return 0, ""
		}
		if method != http.MethodGet {
			written = true
			return 200, `{}`
		}
		if written {
			return 503, `null`
		}
		return 200, list
	}
	p.mu.Unlock()
	if err := b.File(ch, demo.StarsSection, true); err != nil || !written {
		t.Errorf("%v, written %v", err, written)
	}
}
