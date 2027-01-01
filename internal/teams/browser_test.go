package teams

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeBrowserEnv makes this test binary, started as the browser, speak just
// enough of its protocol: a page that answers with its process id, ends the
// process on "die", stops answering on "hang" (all of it on "hang all") and leaves "slow" unanswered.
const fakeBrowserEnv = "TACK_FAKE_BROWSER"

func init() {
	if os.Getenv(fakeBrowserEnv) == "" {
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println("Google Chrome 159.0.8154.113")
		os.Exit(0)
	}
	if os.Getenv(fakeBrowserEnv) == "windows only" && strings.Contains(strings.Join(os.Args, " "), "--headless") {
		os.Exit(1)
	}
	in, out := bufio.NewReader(os.NewFile(3, "in")), os.NewFile(4, "out")
	type target struct {
		ID   string `json:"targetId"`
		Type string `json:"type"`
		URL  string `json:"url"`
	}
	var pages []target
	hung, attached, reloaded := map[string]bool{}, map[string]int{}, false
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
			b, _ := json.Marshal(obj{"method": "Target.targetCreated", "params": obj{"targetInfo": pages[len(pages)-1]}})
			_, _ = out.Write(append(b, 0)) // before its answer, as browsers do
			res = obj{"targetId": id}
		case "Test.link": // one that the system opens here
			made++
			p := target{fmt.Sprint("T", made), "page", m.Params.URL}
			pages = append(pages, p)
			b, _ := json.Marshal(obj{"method": "Target.targetCreated", "params": obj{"targetInfo": p}})
			_, _ = out.Write(append(b, 0))
		case "Target.getTargetInfo":
			for _, p := range pages {
				if p.ID == m.Params.TargetID {
					res = obj{"targetInfo": p}
				}
			}
		case "Target.closeTarget":
			keep := pages[:0]
			for _, p := range pages {
				if p.ID != m.Params.TargetID {
					keep = append(keep, p)
				}
			}
			pages = keep
			b, _ := json.Marshal(obj{"method": "Target.targetDestroyed", "params": obj{"targetId": m.Params.TargetID}})
			_, _ = out.Write(append(b, 0))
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
			case m.Params.Expression == "hang all":
				time.Sleep(time.Hour)
			case m.Params.Expression == "args":
				b, _ := json.Marshal(obj{"id": m.ID, "result": obj{"result": obj{"value": strings.Join(os.Args, " ")}}})
				_, _ = out.Write(append(b, 0))
				continue
			case m.Params.Expression == "hang":
				hung[m.SessionID] = true
			}
			if hung[m.SessionID] || m.Params.Expression == "slow" {
				continue
			}
			if m.Params.Expression == "stored" && !reloaded { // as on the browser's error page
				res = obj{"result": obj{}, "exceptionDetails": obj{"text": "Uncaught (in promise)", "exception": obj{"description": "SecurityError: Failed to read the 'localStorage' property from 'Window': Access is denied for this document.\n at x"}}}
				break
			}
			res = obj{"result": obj{"value": fmt.Sprint(os.Getpid(), m.SessionID)}}
		case "Page.reload":
			reloaded = true
		case "Page.navigate": // what a page says as it loads again
			b, _ := json.Marshal(obj{"method": "Runtime.executionContextsCleared", "params": obj{}, "sessionId": m.SessionID})
			_, _ = out.Write(append(b, 0))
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
	path, after, answers, all := browserPath, reviveAfter, pageAnswers, browserAnswers
	browserPath = func() (string, error) { return exe, nil }
	reviveAfter, pageAnswers, browserAnswers = time.Millisecond, 100*time.Millisecond, 300*time.Millisecond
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
		browserPath, reviveAfter, pageAnswers, browserAnswers = path, after, answers, all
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

// A page that loads over and over, as a sign-in does, has its channels opened
// again at the first time and once it holds still, not at each.
func TestPageThatBounces(t *testing.T) {
	was := pageSettles
	pageSettles = 200 * time.Millisecond
	t.Cleanup(func() { pageSettles = was })
	b, back, _ := fakeBrowser(t)
	ctx := context.Background()
	if err := b.listen(ctx, "heard", func(string) {}); err != nil {
		t.Fatal(err)
	}
	s, err := b.page(ctx)
	if err != nil {
		t.Fatal(err)
	}
	bounce := func() {
		if err := b.call(ctx, s, "Page.navigate", obj{"url": teamsURL}, nil); err != nil {
			t.Fatal(err)
		}
	}
	bounce()
	waitBack(t, back)
	for range 10 {
		bounce()
		time.Sleep(20 * time.Millisecond)
	}
	if len(back) != 0 {
		t.Errorf("%d times while it still loads", len(back))
	}
	waitBack(t, back)
	time.Sleep(3 * pageSettles)
	if len(back) != 0 {
		t.Errorf("%d times more once it held still", len(back))
	}
	bounce() // one much later is the first again
	select {
	case <-back:
	case <-time.After(pageSettles / 2):
		t.Error("a page that loads once has to wait")
	}
	// and one that never holds still isn't left without them
	for start := time.Now(); time.Since(start) < 8*pageSettles; time.Sleep(20 * time.Millisecond) {
		bounce()
	}
	if n := len(back); n < 1 || n > 3 {
		t.Errorf("%d times for a page that never holds still", n)
	}
}

// A browser that answers nothing gives way to another.
func TestStuckBrowserIsReplaced(t *testing.T) {
	b, back, _ := fakeBrowser(t)
	pid, _, _ := strings.Cut(whoAnswers(t, b), "S-")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := b.eval(ctx, "hang all", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("eval: %v", err)
	}
	waitBack(t, back)
	if now, _, _ := strings.Cut(whoAnswers(t, b), "S-"); now == pid {
		t.Errorf("%s still answers", pid)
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

// The window that talks to Teams, closed by the viewer, gives way to another
// at once: nothing has to be asked of it first.
func TestClosedWindowIsReplaced(t *testing.T) {
	b, back, _ := fakeBrowser(t)
	pid, _, _ := strings.Cut(whoAnswers(t, b), "S-")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, id := range []string{"T1", "T2"} {
		if err := b.call(ctx, "", "Target.closeTarget", obj{"targetId": id}, nil); err != nil {
			t.Fatal(err)
		}
		waitBack(t, back)
	}
	if got := whoAnswers(t, b); got != pid+"S-T3" {
		t.Errorf("%s answers, want the third page of %s", got, pid)
	}
	if len(back) != 0 {
		t.Errorf("came back %d times more", len(back))
	}
}

// A link clicked anywhere on the computer may land in this browser. It goes on
// to the viewer's own, and nothing of ours does.
func TestLinkGoesToTheViewersBrowser(t *testing.T) {
	got, was := make(chan string, 9), viewersBrowser
	viewersBrowser = func(link string) error { got <- link; return nil }
	b, back, _ := fakeBrowser(t)
	t.Cleanup(func() { viewersBrowser = was })
	mine := whoAnswers(t, b)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, c := range [][2]string{{"https://site.example/a?b=1#c", "https://site.example/a?b=1#c"}, {"file:///tmp/a.html", "file:///tmp/a.html"}, {"chrome://newtab/", ""}} {
		if err := b.call(ctx, "", "Test.link", obj{"url": c[0]}, nil); err != nil {
			t.Fatal(err)
		}
		select {
		case to := <-got:
			if to != c[1] {
				t.Errorf("%s went on as %q", c[0], to)
			}
		case <-ctx.Done():
			t.Fatalf("%s stayed here", c[0])
		}
	}
	if err := b.call(ctx, "", "Test.link", obj{"url": "chrome://settings/"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := b.create(ctx, obj{"url": "https://teams.cloud.microsoft/x"}, nil); err != nil { // ours
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if len(got) != 0 {
		t.Errorf("%q went on too", <-got)
	}
	if now := whoAnswers(t, b); now != mine || len(back) != 0 {
		t.Errorf("%s answers, was %s", now, mine)
	}
	for at, want := range map[string]string{parkURL: "", "javascript:alert(1)": "", "-x": "", "https:///a": "", "http://a": "http://a"} {
		if to, wait := onward(at); to != want || wait {
			t.Errorf("%s: %q %v", at, to, wait)
		}
	}
	if _, wait := onward("about:blank"); !wait {
		t.Error("a page that is only starting was left")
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

// It runs without windows, and with them only while the viewer signs in.
func TestBrowserHasNoWindow(t *testing.T) {
	b, back, _ := fakeBrowser(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	args := func() (a string) {
		t.Helper()
		if err := b.eval(ctx, "args", &a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	if a := args(); !strings.Contains(a, "--headless=new") || !strings.Contains(a, "Chrome/159.0.0.0 Safari") || strings.Contains(a, "Headless") {
		t.Errorf("at first: %s", a)
	}
	if err := b.Call(ctx, "https://teams.microsoft.com/l/meetup-join/x", false); !errors.Is(err, ErrNoWindow) {
		t.Errorf("a meeting: %v", err)
	}
	if err := b.Call(ctx, "https://site.example/", false); err == nil || errors.Is(err, ErrNoWindow) {
		t.Errorf("another site as a meeting: %v", err)
	}
	if err := b.Show(ctx); err != nil {
		t.Fatal(err)
	}
	waitBack(t, back)
	if a := args(); strings.Contains(a, "headless") || strings.Contains(a, "--user-agent") {
		t.Errorf("to sign in: %s", a)
	}
	if err := b.Reveal(ctx); err != nil || len(back) != 0 { // it is up
		t.Errorf("again: %v, %d", err, len(back))
	}
	if err := b.Park(ctx); err != nil {
		t.Fatal(err)
	}
	if a := args(); strings.Contains(a, "--headless") { // a start now could end the session
		t.Errorf("signed in: %s", a)
	}
	time.Sleep(50 * time.Millisecond)
	var ts struct {
		TargetInfos []targetInfo `json:"targetInfos"`
	}
	if err := b.call(ctx, "", "Target.getTargets", nil, &ts); err != nil || len(ts.TargetInfos) != 1 || len(back) != 0 {
		t.Errorf("left with %v, %d times back, %v", ts.TargetInfos, len(back), err)
	}
}

// Asked to sign in at one start after the other, it has a window for a while.
func TestBrowserWithoutWindowsLosesTheSession(t *testing.T) {
	dir := t.TempDir()
	at := func(ago time.Duration) {
		t.Helper()
		when := time.Now().Add(-ago)
		if err := os.Chtimes(NewBrowser(dir).signInMark(), when, when); err != nil {
			t.Fatal(err)
		}
	}
	wants := func(want bool, when string) {
		t.Helper()
		if NewBrowser(dir).wantsWindow() != want {
			t.Errorf("%s: a window is %v", when, !want)
		}
	}
	wants(false, "at first")
	NewBrowser(dir).askedToSignIn()
	wants(false, "asked once")
	at(4 * 24 * time.Hour)
	NewBrowser(dir).askedToSignIn()
	wants(false, "asked again days later")
	at(time.Hour)
	NewBrowser(dir).askedToSignIn()
	wants(true, "asked twice")
	at(29 * 24 * time.Hour)
	wants(true, "weeks later")
	at(31 * 24 * time.Hour)
	wants(false, "a month later")
}

// Where a policy forbids a browser without windows it has one, minimized.
func TestBrowserThatNeedsWindows(t *testing.T) {
	t.Setenv(fakeBrowserEnv, "windows only")
	path := browserPath
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	browserPath = func() (string, error) { return exe, nil }
	dir := t.TempDir()
	if err := os.MkdirAll(dir+"/Default", 0o700); err != nil {
		t.Fatal(err)
	}
	b, err := OpenBrowser(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close(); browserPath = path })
	whoAnswers(t, b)
	if !b.windowed {
		t.Error("it says it has no window")
	}
}

// The window comes up only for what the viewer has to do.
func TestSignInWindow(t *testing.T) {
	var did []string
	w := &signInWindow{load: func() { did = append(did, "load") }, show: func() { did = append(did, "show") }, park: func() { did = append(did, "park") }}
	w.done()
	w.wanted()
	w.wanted() // too soon to tell
	w.done()   // renewed by itself
	w.parked = w.parked.Add(-time.Minute)
	w.wanted()
	w.loaded = w.loaded.Add(-time.Minute)
	w.wanted()
	w.wanted() // it is up
	w.done()
	if got := strings.Join(did, " "); got != "load park load show park" {
		t.Error(got)
	}
	w.wanted() // the page is on its way out of Teams web: nobody's for a moment
	w.done()
	if got := strings.Join(did, " "); got != "load park load show park" {
		t.Errorf("it chases itself: %s", got)
	}
	for in, want := range map[string]bool{"TypeError: Failed to fetch": true, "HTTP 503": true, "HTTP 400": false, "interaction_required: all refresh tokens expired": false, "": false} {
		if offline(in) != want {
			t.Errorf("offline(%q) = %v", in, !want)
		}
	}
}

// A page that didn't load, as when the network was away, loads again by itself.
func TestPageThatDidNotLoad(t *testing.T) {
	b, _, _ := fakeBrowser(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out string
	if err := b.eval(ctx, "stored", &out); !errors.Is(err, errNoLoad) || !unanswered(err) {
		t.Fatalf("%v", err)
	}
	if err := b.eval(ctx, "stored", &out); err != nil {
		t.Errorf("still not there: %v", err)
	}
}

// What the viewer is told of Teams not answering.
func TestOutage(t *testing.T) {
	now := time.Now()
	long := now.Add(-time.Minute)
	for _, c := range []struct {
		name         string
		begun        []time.Time
		errs         []error
		down, signIn bool
		told         int
	}{
		{"one try that failed", []time.Time{now}, []error{statusError{"x", 0}}, false, false, 0},
		{"for a while", []time.Time{long, now}, []error{statusError{"x", 0}, context.DeadlineExceeded}, true, false, 1},
		{"and back", []time.Time{long, now, now}, []error{errOffline, errOffline, nil}, false, false, 2},
		{"it answers, with an error", []time.Time{long, now}, []error{statusError{"x", 500}, statusError{"x", 429}}, false, false, 0},
		{"it wants a sign-in", []time.Time{long, now}, []error{errSignIn, errNoPage}, true, true, 1},
		{"it wants one in the end", []time.Time{long, now}, []error{context.DeadlineExceeded, errSignIn}, true, true, 2},
	} {
		var o outage
		told := 0
		for i, err := range c.errs {
			if o.tell(c.begun[i], err) {
				told++
			}
		}
		if o.down != c.down || o.signIn != c.signIn || told != c.told {
			t.Errorf("%s: down %v, sign-in %v, told %d times", c.name, o.down, o.signIn, told)
		}
	}
	b := &Bridge{askSignIn: func() {}}
	b.Arriving(ErrShut)
	var got []bool
	b.Reach(func(down bool, signIn func()) { got = append(got, down, signIn != nil) })
	b.Arriving(nil)
	if fmt.Sprint(got) != "[true true false false]" {
		t.Errorf("told %v", got)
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

// Asked for, the window is up before who connects at the start tries again.
func TestSignInAsked(t *testing.T) {
	br, _, _ := fakeBrowser(t)
	whoAnswers(t, br)
	b := attach(Tenant{}, &Remote{page: br}, br)
	select {
	case <-b.SignInAsked():
		t.Fatal("nobody asked")
	default:
	}
	asked := b.SignInAsked()
	b.askSignIn()
	select {
	case <-asked:
	case <-time.After(5 * time.Second):
		t.Fatal("asked for, and nobody knows")
	}
	b.signInUp <- struct{}{} // a second click, before they closed the window
	select {
	case <-b.SignInAsked():
		t.Error("the click for the window they closed brings it back")
	default:
	}
	if !br.Signing() {
		t.Error("the window isn't up")
	}
	b.Woke()
	select {
	case <-b.Awake():
	default:
		t.Error("another network wakes nobody")
	}
}

// The whole browser quit with the sign-in up: it is closed, not up, or who waits
// for it waits for ever.
func TestQuitWhileSigningIn(t *testing.T) {
	b, back, _ := fakeBrowser(t)
	whoAnswers(t, b)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := b.Reveal(ctx); err != nil {
		t.Fatal(err)
	}
	if !b.Signing() || b.Shut() {
		t.Fatal("it isn't up")
	}
	for len(back) > 0 {
		<-back
	}
	b.mu.Lock()
	cmd := b.cmd
	b.mu.Unlock()
	_ = cmd.Process.Kill()
	select {
	case <-back:
	case <-time.After(10 * time.Second):
		t.Fatal("the browser didn't come back")
	}
	if b.Signing() || !b.Shut() {
		t.Error("the sign-in is taken for one still on the screen")
	}
}

// One conversation that didn't come isn't Teams not answering.
func TestOneConversationIsNoOutage(t *testing.T) {
	var err error = oneConv{context.DeadlineExceeded}
	if !errors.As(err, new(oneConv)) || !unanswered(err) {
		t.Error("it isn't what it is")
	}
	if errors.As(error(context.DeadlineExceeded), new(oneConv)) {
		t.Error("everything is one conversation")
	}
}

// A page that loads again takes its sockets with it and says nothing: who
// listens to it is told. Before that there is nobody to tell.
func TestReloadedPageIsTold(t *testing.T) {
	b, back, _ := fakeBrowser(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := b.ready(ctx); err != nil {
		t.Fatal(err)
	}
	told := func() bool {
		select {
		case <-back:
			return true
		case <-time.After(150 * time.Millisecond):
			return false
		}
	}
	if err := b.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if told() {
		t.Error("told of a page nobody listens to")
	}
	if err := b.listen(ctx, callBinding, func(string) {}); err != nil {
		t.Fatal(err)
	}
	if err := b.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if !told() {
		t.Error("the page loaded again and nobody knows")
	}
	b.loaded("another page")
	if told() {
		t.Error("told of another page")
	}
}

// The same with a real browser and the system's own way of opening links. It
// opens windows and the machine's own profile: only for CI's machines.
func TestLinkWithRealBrowser(t *testing.T) {
	if os.Getenv("TACK_REAL_BROWSER") == "" {
		t.Skip("TACK_REAL_BROWSER unset")
	}
	hits := make(chan string, 99)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/link") {
			hits <- r.URL.Path
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	dir := t.TempDir()
	if err := os.MkdirAll(dir+"/Default", 0o700); err != nil {
		t.Fatal(err)
	}
	b, err := OpenBrowser(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.KeepOpen(func() {}, func() {})
	theirs := func() string { // browsers without a profile of ours
		out, _ := exec.Command("sh", "-c", `ps -axo command= | grep 'MacOS/Google Chrome' | grep -v 'user-data-dir\|grep\|Helper'`).Output()
		return strings.TrimSpace(string(out))
	}
	time.Sleep(5 * time.Second)
	about := func(when string) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var got string
		if err := b.ready(ctx); err != nil {
			t.Errorf("%s: %v", when, err)
		}
		err := b.eval(ctx, `JSON.stringify([navigator.userAgent, navigator.userAgentData?.brands.map(b => b.brand).join(), localStorage.getItem('tack-test'), document.visibilityState])`, &got)
		out, _ := exec.Command("sh", "-c", `ps -axo command= | grep 'MacOS/Google Chrome' | grep 'user-data-dir' | grep -v 'grep\|Helper' | grep -c -- --headless=new`).Output()
		t.Logf("%s: windowed %v, processes without windows %s, %s %v", when, b.windowed, strings.TrimSpace(string(out)), got, err)
		if err != nil || strings.Contains(got, "Headless") {
			t.Errorf("%s: %s %v", when, got, err)
		}
	}
	about("at first")
	if b.windowed {
		t.Error("it started with a window")
	}
	for i := range 4 {
		if i == 2 { // the viewer signs in
			ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
			var ok bool
			if err := b.eval(ctx, `(localStorage.setItem('tack-test', 'kept'), true)`, &ok); err != nil {
				t.Error(err)
			}
			time.Sleep(6 * time.Second) // storage reaches the disk in a while
			began := time.Now()
			if err := b.Show(ctx); err != nil {
				t.Errorf("show: %v", err)
			}
			t.Logf("with a window in %s", time.Since(began).Round(time.Millisecond))
			if err := b.Park(ctx); err != nil {
				t.Errorf("park: %v", err)
			}
			t.Logf("parked in %s", time.Since(began).Round(time.Millisecond))
			cancel()
			about("after signing in")
		}
		began := time.Now()
		link := fmt.Sprintf("%s/link%d", srv.URL, i)
		if out, err := exec.Command("open", "-a", "Google Chrome", link).CombinedOutput(); err != nil {
			t.Errorf("open: %v %s", err, out)
		}
		time.Sleep(12 * time.Second)
		n := len(hits)
		for range n {
			<-hits
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		var ts struct {
			TargetInfos []targetInfo `json:"targetInfos"`
		}
		_ = b.call(ctx, "", "Target.getTargets", nil, &ts)
		cancel()
		here := 0
		for _, p := range ts.TargetInfos {
			if p.Type == "page" && p.URL != parkURL {
				here++
			}
		}
		t.Logf("link %d: asked %d times, %d pages that aren't ours left here, theirs: %q (%s)", i, n, here, theirs(), time.Since(began).Round(time.Second))
		if n == 0 || here != 0 || theirs() == "" {
			t.Errorf("link %d didn't get to the viewer's browser", i)
		}
	}
}

// The same as TestReloadedPageIsTold with a real browser: it says so when the
// page loads again, and what listened to the page before listens to the new one.
func TestReloadWithRealBrowser(t *testing.T) {
	if os.Getenv("TACK_REAL_BROWSER") == "" {
		t.Skip("TACK_REAL_BROWSER unset")
	}
	dir := t.TempDir()
	if err := os.MkdirAll(dir+"/Default", 0o700); err != nil {
		t.Fatal(err)
	}
	b, err := OpenBrowser(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	back, heard := make(chan struct{}, 99), make(chan string, 99)
	b.KeepOpen(func() { back <- struct{}{} }, func() {})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	time.Sleep(5 * time.Second)
	if err := b.ready(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.listen(ctx, callBinding, func(s string) { heard <- s }); err != nil {
		t.Fatal(err)
	}
	says := func(text string) {
		t.Helper()
		var ok bool
		if err := b.eval(ctx, `(window.`+callBinding+`('`+text+`'), window.tackWas = true)`, &ok); err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		select {
		case got := <-heard:
			if got != text {
				t.Errorf("heard %q, not %q", got, text)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("%s: nothing heard", text)
		}
	}
	says("before")
	for range len(back) {
		<-back
	}
	began := time.Now()
	if err := b.Park(ctx); err != nil {
		t.Logf("park: %v", err)
	}
	select {
	case <-back:
		t.Logf("told in %s", time.Since(began).Round(time.Millisecond))
	case <-time.After(20 * time.Second):
		t.Fatal("the page loaded again and nobody was told")
	}
	time.Sleep(3 * time.Second)
	var kept bool
	if err := b.eval(ctx, `window.tackWas === true`, &kept); err != nil || kept {
		t.Errorf("it is the page from before: %v %v", kept, err)
	}
	says("after")
}
