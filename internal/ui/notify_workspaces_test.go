package ui

import (
	"errors"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/desktop"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/composer"
)

// said is what the viewer's conversation ch with Teams has from the viewer.
func (w *teamsBehind) said(ch string) (out []string) {
	for _, m := range w.world.Latest(ch, 20) {
		if m.User == w.teams.Self().ID {
			out = append(out, m.Text)
		}
	}
	return out
}

func (w *teamsBehind) receive(text string) string {
	return w.world.Receive(w.dm, slack.Message{Type: "message", User: w.who, Text: text})
}

// A message of the workspace behind can be answered from its notification, as
// one of the workspace in front: the answer goes to its own conversation, and
// nothing changes in the window.
func TestReplyToTheWorkspaceBehind(t *testing.T) {
	w := newTeamsBehind(t)
	a := w.a
	w.receive("chega para a reunião?")
	u := w.center.waitShown(t, a, 1)
	if !u.HasReply || !strings.Contains(u.Body, "chega para a reunião?") {
		t.Fatalf("the notification: %+v", u)
	}
	front := a.Core()
	w.center.respond(a, desktop.UserNotificationEvent{ID: u.ID, Kind: "reply", Index: -1, Reply: "já estou indo"})
	w.until("the answer", 10*time.Second, func() bool { return slices.Contains(w.said(w.dm), "já estou indo") })
	if a.Core() != front || len(w.switched) != 0 {
		t.Errorf("answering changed the workspace in front (asked for %v)", w.switched)
	}
	w.until("it to be read", 10*time.Second, func() bool { n := w.teams.Count(w.dm); return !n.Unread && n.Mentions == 0 })
}

// A notification that came with its workspace in front is answered there after
// another took its place.
func TestReplyAfterTheSwitch(t *testing.T) {
	w := newTeamsBehind(t)
	a := w.a
	n := &desktopNote{Account: WorkspaceKey(w.teams), Channel: w.dm, Msg: "1700000000.000100"}
	a.toastActivated(n, toastActivation{Type: "reply", Channel: w.dm, Reply: "respondo daqui", Index: -1})
	w.until("the answer", 10*time.Second, func() bool { return slices.Contains(w.said(w.dm), "respondo daqui") })

	// of a workspace that was signed out since: it is told, with what was written
	before := len(w.center.shown)
	n.Account = "T0GONE|U0GONE"
	a.toastActivated(n, toastActivation{Type: "reply", Channel: w.dm, Reply: "e esta não chega", Index: -1})
	if u := w.center.waitShown(t, a, before+1); u.Body != "e esta não chega" || u.HasReply {
		t.Errorf("the notification: %+v", u)
	}
}

// A message that wasn't sent is told of in a notification, in the workspace in
// front and in one behind (Slack's showMessageSendFailedNotification).
func TestToldOfAMessageNotSent(t *testing.T) {
	w := newTeamsBehind(t)
	a := w.a
	fail := func(method string, _ url.Values) (any, bool) {
		if method == "chat.postMessage" {
			return map[string]any{"ok": false, "error": "cannot_post"}, true
		}
		return nil, false
	}
	w.push.SetHook(fail)
	err := composer.SendText(t.Context(), w.teams, w.dm, "", "isto não vai")
	if err == nil {
		t.Fatal("it went")
	}
	// it is in the conversation, which nobody had opened, once somebody does
	w.teams.PrefetchHistory(w.dm)
	w.until("the message that wasn't sent, in its conversation", 10*time.Second, func() bool {
		tl := w.teams.S.Timeline(w.dm)
		return tl != nil && slices.ContainsFunc(tl.Msgs, func(m slack.Message) bool { return m.Text == "isto não vai" })
	})
	u := w.center.waitShown(t, a, 1)
	// in the language of the workspace in front, as the rest of the window
	if u.Title != nsGrowl.T("Couldn’t send to {channel}", "channel", w.name) || u.Body != "isto não vai" || u.HasReply {
		t.Errorf("of the workspace behind: %+v", u)
	}

	w.slacks.SetHook(fail)
	c, ch := a.Core(), ""
	for _, id := range c.S.ConvIDs() {
		if v, ok := c.Conv(id); ok && v.Kind == "channel" && v.Member {
			ch = id
			break
		}
	}
	err = composer.SendText(t.Context(), c, ch, "", "nem isto")
	if se := (*slack.Error)(nil); !errors.As(err, &se) {
		t.Fatalf("it says %v", err)
	}
	if u := w.center.waitShown(t, a, 2); !strings.Contains(u.Title, "#") || !strings.Contains(u.Body, "nem isto") || u.HasReply {
		t.Errorf("of the workspace in front: %+v", u)
	}

	// a click goes to it, where it can be sent again
	w.center.respond(a, desktop.UserNotificationEvent{ID: w.center.waitShown(t, a, 2).ID, Kind: "click", Index: -1})
	w.until("the message and its Retry", 20*time.Second, func() bool {
		return slices.Contains(w.drawnFrame(), "Message failed to send.")
	})
	w.shotTo(t, os.Getenv("TACK_INLINE_SHOTS_DIR"), "not-sent")

	// one that can't be sent again is told of where it was written
	w.slacks.SetHook(func(method string, _ url.Values) (any, bool) {
		if method == "chat.postMessage" {
			return map[string]any{"ok": false, "error": "restricted_action_read_only_channel"}, true
		}
		return nil, false
	})
	_ = composer.SendText(t.Context(), c, ch, "", "aqui não pode")
	w.settle(500 * time.Millisecond)
	if n := len(w.center.shown); n != 2 {
		t.Errorf("%d notifications; the last: %+v", n, w.center.shown[n-1])
	}
	// but an answer written in a notification, which is in no conversation to be seen
	a.toastActivated(&desktopNote{Account: WorkspaceKey(c), Channel: ch, Msg: "1.1"}, toastActivation{Type: "reply", Channel: ch, Reply: "nem daqui", Index: -1})
	if u := w.center.waitShown(t, a, 3); u.Title != nsGrowl.T("Couldn’t send message") || u.Body != "nem daqui" || u.HasReply {
		t.Errorf("of an answer that can't go: %+v", u)
	}
}
