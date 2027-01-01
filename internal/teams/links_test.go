package teams

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestLinks(t *testing.T) {
	b, _, call := serveRemote(t)
	b.remote.me.Tenant = "tenant"
	ch, _ := b.idOf("19:t@thread.tacv2")
	dm, _ := b.idOf(chatID)
	call("conversations.history", "channel", ch)
	const own = "https://contoso.slack.com/archives/"
	reply := own + ch + "/p1700000005000000?thread_ts=1700000004.000000&cid=" + ch
	out := b.LinkOut(reply)
	u, err := url.Parse(out)
	if err != nil || u.Host != "teams.microsoft.com" || !strings.HasPrefix(u.Path, "/l/message/19:t@thread.tacv2/1700000005000") || u.Query().Get("parentMessageId") != "1700000004000" || u.Query().Get("tenantId") != "tenant" {
		t.Errorf("a reply goes out as %s", out)
	}
	for _, l := range []string{reply, own + dm + "/p1700000002000000", own + dm, own + ch} {
		if back, handled := b.LinkIn(b.LinkOut(l)); back != l || handled {
			t.Errorf("%s came back as %s", l, back)
		}
	}
	ana := b.userID("8:orgid:ana")
	for id, want := range map[string]string{ch: "19:t@thread.tacv2", dm: chatID, ana: "ana"} { // an id of this app's means nothing elsewhere
		if got := b.LinkOut(id); got != want {
			t.Errorf("the id %s goes out as %s", id, got)
		}
	}
	for _, l := range []string{"CHAMADO2027", "texto", "https://outra.slack.com/archives/" + ch, own + "C0DESCONHECIDO", "https://example.com/l/message/x/1"} {
		if got := b.LinkOut(l); got != l {
			t.Errorf("changed %s to %s", l, got)
		}
		if got, handled := b.LinkIn(l); got != l || handled {
			t.Errorf("took %s for %s", l, got)
		}
	}
	for _, l := range []string{reply, own + dm + "/p1700000002000000", own + dm, own + ch} {
		app := b.LinkApp(l)
		if back, handled := b.LinkIn(app); back != l || handled || !strings.HasPrefix(app, "tack://teams/l/") || strings.Contains(app, "Name") || strings.Contains(app, "tenant") {
			t.Errorf("%s became %s and came back as %s", l, app, back)
		}
		if at := appLinkRe.FindString("veja " + app + " ok"); at != app {
			t.Errorf("found %q in a text with %q", at, app)
		}
	}
	if got := b.LinkApp("https://example.com/"); got != "" {
		t.Errorf("a link of this app's for another site: %s", got)
	}
	tab := "https://teams.microsoft.com/l/channel/" + url.PathEscape("19:t@thread.tacv2") + "/" + url.PathEscape("tab::t1") + "?groupId=g"
	if got, handled := b.LinkIn(tab); got != tab || handled {
		t.Errorf("a tab opened as its channel: %s", got)
	}
	ana = b.userID("8:orgid:ana")
	b.umu.Lock()
	who := b.users[ana]
	who.Email = "ana@contoso.example"
	b.users[ana] = who
	b.umu.Unlock()
	const team = "https://contoso.slack.com/team/"
	if got := b.LinkOut(team + ana); got != "https://teams.microsoft.com/l/chat/0/0?users=ana%40contoso.example" || b.LinkApp(team+ana) != "" {
		t.Errorf("a person goes out as %s", got)
	}
	if got := b.LinkOut(team + "U0NOBODY"); got != team+"U0NOBODY" {
		t.Errorf("nobody goes out as %s", got)
	}
	opened := make(chan string, 1)
	b.OpenCall = func(u string) { opened <- u }
	const meet = "https://teams.microsoft.com/l/meetup-join/19%3ameeting_x%40thread.v2/0?context=%7b%7d"
	if _, handled := b.LinkIn(meet); !handled {
		t.Fatal("a meeting's link isn't the app's to open")
	}
	if _, handled := b.LinkIn(strings.Replace(meet, "https://teams.microsoft.com", "tack://teams", 1)); handled {
		t.Error("a page can open a meeting with a link of this app's")
	}
	select {
	case got := <-opened:
		if got != meet {
			t.Errorf("opened %s", got)
		}
	case <-time.After(time.Second):
		t.Error("never opened")
	}
}
