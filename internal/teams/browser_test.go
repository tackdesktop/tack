package teams

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeBrowserEnv makes this test binary, started as the browser, speak just
// enough of its protocol: a page that answers with its process id, ends the
// process on "die", stops answering on "hang" and leaves "slow" unanswered.
const fakeBrowserEnv = "TACK_FAKE_BROWSER"

func init() {
	if os.Getenv(fakeBrowserEnv) == "" {
		return
	}
	in, out := bufio.NewReader(os.NewFile(3, "in")), os.NewFile(4, "out")
	type target struct {
		ID   string `json:"targetId"`
		Type string `json:"type"`
		URL  string `json:"url"`
	}
	var pages []target
	hung, attached := map[string]bool{}, map[string]int{}
	made := 0
	for {
		line, err := in.ReadBytes(0)
		if err != nil {
			os.Exit(0)
		}
		var m struct {
			ID        int    `json:"id"`
			Method    string `json:"method"`
			SessionID string `json:"sessionId"`
			Params    struct{ URL, TargetID, Expression string }
		}
		_ = json.Unmarshal(line[:len(line)-1], &m)
		var res any = obj{}
		switch m.Method {
		case "Target.createTarget":
			made++
			id := fmt.Sprint("T", made)
			pages = append(pages, target{id, "page", m.Params.URL})
			res = obj{"targetId": id}
		case "Target.closeTarget":
			keep := pages[:0]
			for _, p := range pages {
				if p.ID != m.Params.TargetID {
					keep = append(keep, p)
				}
			}
			pages = keep
		case "Target.getTargets":
			res = obj{"targetInfos": pages}
		case "Target.attachToTarget":
			s := "S-" + m.Params.TargetID
			if attached[s]++; attached[s] > 1 {
				s += fmt.Sprint("#", attached[s])
			}
			res = obj{"sessionId": s}
		case "Runtime.evaluate":
			switch {
			case m.Params.Expression == "die":
				os.Exit(1)
			case m.Params.Expression == "hang":
				hung[m.SessionID] = true
			}
			if hung[m.SessionID] || m.Params.Expression == "slow" {
				continue
			}
			res = obj{"result": obj{"value": fmt.Sprint(os.Getpid(), m.SessionID)}}
		case "Browser.close":
			os.Exit(0)
		}
		b, _ := json.Marshal(obj{"id": m.ID, "result": res})
		_, _ = out.Write(append(b, 0))
	}
}

func fakeBrowser(t *testing.T) (b *Browser, back chan struct{}, lost *atomic.Int32) {
	t.Helper()
	t.Setenv(fakeBrowserEnv, "1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path, after, answers := browserPath, reviveAfter, pageAnswers
	browserPath = func() (string, error) { return exe, nil }
	reviveAfter, pageAnswers = time.Millisecond, 100*time.Millisecond
	dir := t.TempDir()
	if err := os.MkdirAll(dir+"/Default", 0o700); err != nil {
		t.Fatal(err)
	}
	b, err = OpenBrowser(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		b.Close()
		browserPath, reviveAfter, pageAnswers = path, after, answers
	})
	back, lost = make(chan struct{}, 9), &atomic.Int32{}
	b.KeepOpen(func() { back <- struct{}{} }, func() { lost.Add(1) })
	return b, back, lost
}

func whoAnswers(t *testing.T, b *Browser) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var who string
	if err := b.eval(ctx, "who", &who); err != nil {
		t.Fatal(err)
	}
	return who
}

func waitBack(t *testing.T, back chan struct{}) {
	t.Helper()
	select {
	case <-back:
	case <-time.After(10 * time.Second):
		t.Fatal("it never came back")
	}
}

// A browser that ends by itself is opened again, as often as it takes.
func TestBrowserComesBack(t *testing.T) {
	b, back, _ := fakeBrowser(t)
	was := whoAnswers(t, b)
	for range 2 {
		if err := b.eval(context.Background(), "die", nil); err == nil {
			t.Fatal("it didn't end")
		}
		waitBack(t, back)
		now := whoAnswers(t, b)
		if now == was {
			t.Error("the same browser answers")
		}
		was = now
	}
	b.Close()
	time.Sleep(50 * time.Millisecond)
	if !b.Gone() || len(back) != 0 {
		t.Error("it was opened again after Close")
	}
}

// A page that crashed gives way to another, in the same browser.
func TestCrashedPageIsReplaced(t *testing.T) {
	b, back, _ := fakeBrowser(t)
	pid, _, _ := strings.Cut(whoAnswers(t, b), "S-")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := b.eval(ctx, "hang", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("eval: %v", err)
	}
	waitBack(t, back)
	if got := whoAnswers(t, b); got != pid+"S-T2" {
		t.Errorf("%s answers, want the new page of %s", got, pid)
	}
}

// An answer that takes too long isn't a reason to attach to the page again.
func TestSlowAnswerKeepsTheSession(t *testing.T) {
	b, back, _ := fakeBrowser(t)
	was := whoAnswers(t, b)
	for range 3 {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		if err := b.eval(ctx, "slow", nil); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("eval: %v", err)
		}
		cancel()
	}
	if now := whoAnswers(t, b); now != was || len(back) != 0 {
		t.Errorf("%s answers, was %s", now, was)
	}
}

// One that doesn't come back is told once, and still tried.
func TestBrowserLostIsTold(t *testing.T) {
	b, back, lost := fakeBrowser(t)
	exe := browserPath
	var tries atomic.Int32
	browserPath = func() (string, error) {
		if tries.Add(1) < 6 {
			return "", errors.New("gone for a while")
		}
		return exe()
	}
	_ = b.eval(context.Background(), "die", nil)
	waitBack(t, back)
	if n := lost.Load(); n != 1 {
		t.Errorf("told %d times", n)
	}
	whoAnswers(t, b)
}

// The window comes up only for what the viewer has to do.
func TestSignInWindow(t *testing.T) {
	var did []string
	w := &signInWindow{load: func() { did = append(did, "load") }, show: func() { did = append(did, "show") }, park: func() { did = append(did, "park") }}
	w.done()
	w.wanted()
	w.wanted() // too soon to tell
	w.done()   // renewed by itself
	w.wanted()
	w.loaded = w.loaded.Add(-time.Minute)
	w.wanted()
	w.wanted() // it is up
	w.done()
	if got := strings.Join(did, " "); got != "load park load show park" {
		t.Error(got)
	}
	for in, want := range map[string]bool{"TypeError: Failed to fetch": true, "HTTP 503": true, "HTTP 400": false, "interaction_required: all refresh tokens expired": false, "": false} {
		if offline(in) != want {
			t.Errorf("offline(%q) = %v", in, !want)
		}
	}
}

// The sign-in window stays closed when the viewer closes it, and comes up when
// asked for.
func TestSignInWindowIsClosed(t *testing.T) {
	b, _, _ := fakeBrowser(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	whoAnswers(t, b)
	if b.Shut() {
		t.Error("closed before it was up")
	}
	if err := b.Show(ctx); err != nil {
		t.Fatal(err)
	}
	pages := func() (urls []string) {
		var ts struct {
			TargetInfos []struct {
				ID  string `json:"targetId"`
				URL string `json:"url"`
			} `json:"targetInfos"`
		}
		if err := b.call(ctx, "", "Target.getTargets", nil, &ts); err != nil {
			t.Fatal(err)
		}
		for _, p := range ts.TargetInfos {
			urls = append(urls, p.ID+" "+p.URL)
		}
		return urls
	}
	id, _, _ := strings.Cut(pages()[0], " ")
	if err := b.call(ctx, "", "Target.closeTarget", obj{"targetId": id}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := b.page(ctx); !errors.Is(err, errNoPage) {
		t.Errorf("page: %v", err)
	}
	if got := pages(); len(got) != 1 || !strings.HasSuffix(got[0], parkURL) {
		t.Errorf("after it was closed: %v", got)
	}
	if !b.Shut() || b.Shut() {
		t.Error("told other than once")
	}
	if err := b.Show(ctx); err != nil {
		t.Fatal(err)
	}
	if b.Shut() || !b.signing {
		t.Error("asked for, it isn't up")
	}
}
