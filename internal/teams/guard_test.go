package teams

import (
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/openurl"
	"github.com/some-du6e/clack/internal/ui/sharelink"
)

// The local server has the viewer's conversations behind it. Whoever learns
// its address (a page a received picture opened as, a browser's history)
// gets nothing from it without the token.
func TestAddressAloneOpensNothing(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	base := b.Session().FS.URL
	ch, _ := b.idOf(chatID)
	do := func(method, at string, f url.Values) (int, string) {
		req, _ := http.NewRequest(method, base+at, strings.NewReader(f.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(body)
	}
	q := url.Values{"channel": {ch}, "text": {"x"}, "limit": {"5"}}
	for _, at := range []string{"api/conversations.history", "api/chat.postMessage", "api/client.userBoot", "api/client.getWebSocketURL"} {
		if code, body := do("POST", at, q); code != http.StatusForbidden || strings.Contains(body, "messages") {
			t.Errorf("%s without the token: %d %s", at, code, body)
		}
		bad := url.Values{"token": {"xoxc-fake"}, "channel": {ch}, "text": {"x"}}
		if code, _ := do("POST", at, bad); code != http.StatusForbidden {
			t.Errorf("%s with another token: %d", at, code)
		}
	}
	good := url.Values{"token": {b.Session().Creds().Token}, "channel": {ch}}
	if code, _ := do("GET", "api/conversations.history?"+good.Encode(), nil); code != http.StatusNotFound {
		t.Errorf("a call as a page: %d", code)
	}
	for _, at := range []string{"auth", "photos/x", "canvas/-/x", "files-pri/x", "ws"} {
		if code, _ := do("GET", at, nil); code != http.StatusNotFound {
			t.Errorf("%s: %d", at, code)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(base, "http")+"ws/0123456789abcdef0123456789abcdef", nil); err == nil {
		c.CloseNow()
		t.Error("the socket opened with another token")
	}
	for _, a := range p.asked {
		if strings.HasPrefix(a, "POST") && strings.Contains(a, "/messages") {
			t.Errorf("something was sent: %s", a)
		}
	}
	if m := call("conversations.history", "channel", ch, "limit", "5"); m["ok"] != true {
		t.Errorf("the client itself: %v", m)
	}
}

// Somebody's picture is served only when it is one, and can do nothing in a
// browser.
func TestReceivedPictureIsOnlyAPicture(t *testing.T) {
	b, _, _ := serveRemote(t)
	data := func(kind string, raw []byte) string {
		return "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(raw)
	}
	var buf strings.Builder
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	get := func(src string) *http.Response {
		fs := b.pictures("m", `<img src="`+src+`" width="2" height="2">`)
		if len(fs) != 1 {
			t.Fatalf("%d pictures", len(fs))
		}
		res, err := http.Get(fs[0].URLPrivate)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res
	}
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	for _, kind := range []string{"image/svg+xml", "image/png"} { // whatever it says it is
		if res := get(data(kind, svg)); res.StatusCode != http.StatusNotFound {
			t.Errorf("a drawing with a script, as %s: %d %s", kind, res.StatusCode, res.Header.Get("Content-Type"))
		}
	}
	res := get(data("image/svg+xml", []byte(buf.String())))
	h := res.Header
	if res.StatusCode != 200 || h.Get("Content-Type") != "image/png" || h.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("a picture: %d %v", res.StatusCode, h)
	}
}

// The address never leaves the app: not to the browser, the clipboard or
// Slack's image proxy.
func TestLocalAddressStaysHere(t *testing.T) {
	b, _, _ := serveRemote(t)
	base := b.Session().Creds().TeamURL
	openurl.Keep(base)
	t.Cleanup(func() { openurl.Keep("") })
	at := base + "img/teams/media/X"
	proxied := slack.ImageProxyBase + url.QueryEscape(at)
	for _, u := range []string{at, proxied} {
		if _, err := openurl.Check(u); err == nil {
			t.Errorf("the browser would open %s", u)
		}
		if got := sharelink.Out(u); got != "" {
			t.Errorf("copied: %s", got)
		}
	}
	if got := slack.ProxyImage(at); got != "" {
		t.Errorf("Slack's proxy would be told: %s", got)
	}
	if _, err := openurl.Check("https://example.com/a"); err != nil || sharelink.Out("texto") != "texto" {
		t.Error("other links stopped working")
	}
}

// What Slack does to a reply and Teams can't: asked of the bridge, it used
// to save the message with no text, or delete it.
func TestReplyIsNeverBlanked(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	ch, _ := b.idOf(chatID)
	p.set("POST conversations/"+chatID+"/messages", `{"OriginalArrivalTime":1700000600000}`)
	sent := call("chat.postMessage", "channel", ch, "text", "minha resposta")
	ts, _ := sent["ts"].(string)
	if ts == "" {
		t.Fatalf("not sent: %v", sent)
	}
	p.mu.Lock()
	n := len(p.asked)
	p.mu.Unlock()
	for name, kv := range map[string][]string{
		"to the channel":   {"chat.update", "reply_broadcast", "true"},
		"files changed":    {"chat.update", "text", "outra", "file_ids", "[]"},
		"nothing in it":    {"chat.update", "text", "  "},
		"from the channel": {"chat.delete", "broadcast_delete", "true"},
	} {
		if m := call(kv[0], append([]string{"channel", ch, "ts", ts}, kv[1:]...)...); m["ok"] == true {
			t.Errorf("%s: said it worked", name)
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.asked) != n {
		t.Errorf("Teams was asked: %v", p.asked[n:])
	}
	if !b.Session().World.Has(ch, ts) {
		t.Error("the message is gone")
	}
}

// An action nobody carries out says so.
func TestNothingPretendsToWork(t *testing.T) {
	_, _, call := serveRemoteAs(t, true)
	for _, m := range []string{"users.admin.inviteBulk", "users.admin.createSharedInvite", "users.inviteRequests.create", "huddles.scheduled.new", "files.delete",
		"canvases.create", "canvases.edit", "conversations.canvases.create", "lists.create", "lists.records.create", "users.emailtoken.create", "emoji.add",
		"feedback.submitUserFeedback", "activity.clearAll", "moderation.flags.create", "users.channelSections.createLink", "conversations.addTab", "something.createNew"} {
		if r := call(m, "emails", "a@contoso.example", "channel", "C1"); r["ok"] == true {
			t.Errorf("%s: said it worked", m)
		}
	}
	for _, m := range []string{"users.prefs.set", "drafts.list", "users.channelSections.list", "emoji.list", "activity.feed", "search.save"} {
		if r := call(m, "name", "x", "value", "y"); r["error"] == "restricted_action" {
			t.Errorf("%s: refused", m)
		}
	}
}
