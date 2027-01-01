package huddleui

import (
	"image"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/fakeslack"
	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/store"
	"github.com/some-du6e/clack/internal/ui/composer"
	"github.com/some-du6e/clack/internal/ui/messages"
	"github.com/some-du6e/clack/internal/ui/theme/pixeltest"
)

// Open thread shows what is written beside the huddle in its own window, next
// to the call, and a second press puts it away.
func TestHuddleChatPanel(t *testing.T) {
	const W, H = 960, 600
	e, _ := windowShotEnv(t, false, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	c := slack.New(slack.Creds{Token: "xoxc-test", Cookie: "xoxd-test", UserID: huddle.FakeSelfUser, TeamURL: srv.URL + "/", EnterpriseURL: srv.URL + "/"})
	c.EdgeURL = srv.URL + "/edge/" // never Slack's own
	e.h.app.C = c
	e.h.app.ServeOffline()
	e.h.app.S.SetLatest(hcChannel, []slack.Message{
		{Type: "message", TS: "1700000001.000000", User: huddle.FakeRemoteUser, Text: "the link I was talking about"},
		{Type: "message", TS: "1700000002.000000", User: huddle.FakeSelfUser, Text: "got it, thanks"},
	}, false)
	settle(t, e, W, H)
	render(t, "window-chat-closed", W, H, func(gtx C) { e.w.layout(gtx) })
	bar := e.w.moreBtn
	e.w.toggleChat()
	img := render(t, "window-chat", W, H, func(gtx C) { e.w.layout(gtx) })
	if _, ok := e.w.chat.list.(*messages.ThreadView); !ok {
		t.Errorf("the huddle has a thread, and it shows %T", e.w.chat.list)
	}
	if e.w.chat.list == nil || e.w.chat.comp == nil || e.w.chat.ch != hcChannel {
		t.Fatalf("no conversation: %+v", e.w.chat.ch)
	}
	if e.w.moreBtn.Max.X >= bar.Max.X {
		t.Error("the call didn't make room")
	}
	if e.w.chat.compH <= 0 || e.w.chat.compH > H*shotScale/2 {
		t.Errorf("the composer is %d px high", e.w.chat.compH)
	}
	side := image.Rect((W-chatPanelW)*shotScale, 0, W*shotScale, H*shotScale)
	if n := pixeltest.Count(img, side, e.h.th.C.Bg, 6); n < side.Dx()*side.Dy()/2 {
		t.Errorf("the panel isn't the theme's background (%d px)", n)
	}
	// a huddle with no thread, as in a chat: the conversation itself
	tweak := e.w.tweak
	e.w.tweak = func(st *huddle.State) { tweak(st); st.ThreadTS = "" }
	render(t, "window-chat-conversation", W, H, func(gtx C) { e.w.layout(gtx) })
	if _, ok := e.w.chat.list.(*messages.ChannelView); !ok {
		t.Errorf("no thread, and it shows %T", e.w.chat.list)
	}
	rows := 0
	for end := time.Now().Add(10 * time.Second); rows < 2 && time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		render(t, "window-chat-conversation", W, H, func(gtx C) { e.w.layout(gtx) })
		if v, ok := e.w.chat.list.(*messages.ChannelView); ok {
			rows = len(v.VisibleRows())
		}
	}
	if rows < 2 {
		t.Errorf("%d rows of the conversation", rows)
	}
	e.w.tweak = tweak
	e.w.toggleChat()
	render(t, "window-chat-again", W, H, func(gtx C) { e.w.layout(gtx) })
	if e.w.chat.comp != nil || e.w.moreBtn != bar {
		t.Error("it stayed")
	}
}

// The workspace comes to the front or leaves it, which drops what its
// conversations have (messages.ForgetCore, composer.ForgetCore): the panel's
// starts again, with what was being written.
func TestHuddleChatOutlivesTheSwitch(t *testing.T) {
	const W, H = 960, 600
	fs, err := fakeslack.Start(fakeslack.Small)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fs.Close() })
	e, _ := windowShotEnv(t, false, 2)
	app := e.h.app
	app.C = slack.New(fs.Creds())
	app.ServeOffline()
	e.w.toggleChat()
	t.Cleanup(func() { e.w.chat.drop(); composer.ForgetCore(app) })
	lay := func() { render(t, "window-chat-moved", W, H, func(gtx C) { e.w.layout(gtx) }) }
	lay()
	was := e.w.chat.comp
	if was == nil {
		t.Fatal("no field")
	}
	was.TypeText("chego em cinco minutos")
	lay()
	e.c.mu.Lock()
	e.c.win = e.w
	e.c.mu.Unlock()
	e.c.Moved()
	messages.ForgetCore(app)
	composer.ForgetCore(app)
	got := ""
	for end := time.Now().Add(10 * time.Second); got == "" && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		lay()
		if c := e.w.chat.comp; c != nil && c != was {
			got = c.DocText()
		}
	}
	if got != "chego em cinco minutos" {
		t.Errorf("the field has %q", got)
	}
}

// What is being written beside a huddle goes on being one draft when the
// workspace in front, which is another, changes.
func TestHuddleDraftIsOne(t *testing.T) {
	const W, H = 960, 600
	fs, err := fakeslack.Start(fakeslack.Small)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fs.Close() })
	e, _ := windowShotEnv(t, false, 2)
	app := e.h.app
	app.C = slack.New(fs.Creds())
	app.ServeOffline()
	front := core.New(slack.New(fs.Creds()), store.New(t.TempDir()))
	t.Cleanup(func() { _ = front.Close() })
	e.w.toggleChat()
	t.Cleanup(func() { e.w.chat.drop(); composer.ForgetCore(app) })
	lay := func() { render(t, "window-chat-draft", W, H, func(gtx C) { e.w.layout(gtx) }) }
	lay()
	field, before := e.w.chat.comp, len(fs.LiveDrafts())
	until := func(what string, f func() bool) {
		t.Helper()
		for end := time.Now().Add(15 * time.Second); !f(); time.Sleep(30 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal(what)
			}
			lay()
		}
	}
	field.TypeText("chego em cinco")
	until("the draft wasn't saved", func() bool { return len(fs.LiveDrafts()) == before+1 })
	messages.ForgetCore(front)
	composer.ForgetCore(front)
	field.TypeText(" minutos")
	until("the rest wasn't saved", func() bool {
		return slices.ContainsFunc(fs.LiveDrafts()[before:], func(d fakeslack.Draft) bool { return strings.Contains(string(d.Blocks), "cinco minutos") })
	})
	if n := len(fs.LiveDrafts()) - before; n != 1 {
		t.Errorf("%d drafts of one field", n)
	}
}
