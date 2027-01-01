package teams

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"
)

func (p *fakePage) set(k, v string) {
	p.mu.Lock()
	p.answer[k] = v
	p.mu.Unlock()
}

func (p *fakePage) count(part string) (n int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, a := range p.asked {
		if strings.Contains(a, part) {
			n++
		}
	}
	return n
}

func TestOwnStatus(t *testing.T) {
	_, p, call := serveRemoteAs(t, true)
	// refused by Teams: nothing changes here
	if r := call("users.setPresence", "presence", "away"); r["error"] != "restricted_action" {
		t.Errorf("a refused presence: %v", r)
	}
	if r := call("users.getPresence"); r["manual_away"] != false {
		t.Errorf("after a refusal: %v", r)
	}
	p.set("PUT /v1/me/forceavailability/", "null")
	p.set("PUT /v1/me/publishnote", "null")
	if r := call("users.setPresence", "presence", "away"); r["ok"] != true {
		t.Fatalf("away: %v", r)
	}
	if r := call("users.getPresence"); r["presence"] != "away" || r["manual_away"] != true {
		t.Errorf("away: %v", r)
	}
	if r := call("dnd.setSnooze", "num_minutes", "30"); r["snooze_enabled"] != true {
		t.Errorf("snooze: %v", r)
	}
	if r := call("dnd.info"); r["snooze_enabled"] != true {
		t.Errorf("dnd.info: %v", r)
	}
	if r := call("dnd.endSnooze"); r["ok"] != true || r["snooze_enabled"] != false {
		t.Errorf("end: %v", r)
	}
	r := call("users.profile.set", "profile", `{"status_text":"almoço","status_emoji":":hamburger:","status_expiration":0}`)
	if prof, _ := r["profile"].(map[string]any); r["ok"] != true || prof["status_text"] != "almoço" {
		t.Errorf("status: %v", r)
	}
	// what the "Set a status" dialog saves
	dialog := `{"status_text":"foco","status_emoji":":headphones:","status_text_canonical":"","status_expiration":0,"status_duration":"today","ooo_message":""}`
	r = call("users.profile.set", "profile", dialog)
	if prof, _ := r["profile"].(map[string]any); r["ok"] != true || prof["status_text"] != "foco" {
		t.Errorf("the dialog's status: %v", r)
	}
	if r := call("users.profile.set", "profile", `{"display_name":"Outro"}`); r["ok"] != false {
		t.Error("changed the name, which is the company's")
	}
}

func TestNotes(t *testing.T) {
	for in, want := range map[string][2]string{
		"<p>🍔 almoço</p>":                   {"almoço", ":hamburger:"},
		"volto &amp; respondo":              {"volto & respondo", ":speech_balloon:"},
		"foco<pinnednote></pinnednote>":     {"foco", ":speech_balloon:"},
		"<pinnednote></pinnednote><p> </p>": {"", ""},
	} {
		if text, icon := noteStatus(noteText(in)); text != want[0] || icon != want[1] {
			t.Errorf("%q: %q %q", in, text, icon)
		}
	}
	b := New(Tenant{}, nil)
	b.setNote("x", presence{Note: "velho", Until: time.Now().Add(-time.Hour)})
	if first(b.noteOf("x")) != "" {
		t.Error("an expired note is still there")
	}
	if !expiry("9999-12-31T23:59:59.999Z").IsZero() || !expiry("").IsZero() {
		t.Error("never should be no expiry")
	}
}

func TestMuteAndUnread(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	dm, ch := b.byConv[chatID], b.byConv["19:t@thread.tacv2"]
	call("conversations.history", "channel", dm)
	p.set("PUT conversations/"+chatID+"/properties?name=", "null")
	mute := func(ch, on string) map[string]any {
		return call("users.prefs.setNotifications", "global", "false", "channel_ids", ch, "prefs", `[{"name":"muted","value":"`+on+`"}]`)
	}
	muted := func() string {
		prefs, _ := call("users.prefs.get")["prefs"].(map[string]any)
		s, _ := prefs["muted_channels"].(string)
		return s
	}
	if r := mute(dm, "true"); r["ok"] != true || !strings.Contains(muted(), dm) || p.count("name=alerts") != 1 {
		t.Errorf("mute: %v, %q", r, muted())
	}
	// a channel has levels in Teams instead (TestChannelLevels); refused
	// there, it isn't muted here either
	if r := mute(ch, "true"); r["ok"] == true || p.count("name=alerts") != 1 || strings.Contains(muted(), ch) {
		t.Errorf("mute a channel: %v", r)
	}
	// unmuted on the phone
	c := rawConversation{ID: chatID}
	c.Properties.Alerts = "true"
	b.settled(dm, c)
	if strings.Contains(muted(), dm) {
		t.Errorf("still muted: %q", muted())
	}

	call("conversations.mark", "channel", dm, "ts", "1700000002.000000")
	eventually(t, "the read mark wasn't sent", func() bool { return p.count("name=consumptionhorizon") == 1 })
	if r := call("conversations.mark", "channel", dm, "ts", "1700000001.000000"); r["ok"] != true || p.count("name="+bookmark) != 1 {
		t.Errorf("unread: %v", r)
	}
	if _, ok := marked(b.own.marks[dm]); !ok {
		t.Errorf("mark: %q", b.own.marks[dm])
	}
	call("conversations.mark", "channel", dm, "ts", "1700000002.000000") // read again: the mark goes
	eventually(t, "the unread mark stayed", func() bool { return p.count("name="+bookmark) == 2 })
}

func TestGroups(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	const conv = "19:m@thread.v2"
	g, dm, ana := b.byConv[conv], b.byConv[chatID], b.userID("8:orgid:ana")
	for _, k := range []string{"PUT threads/" + conv + "/members", "PUT threads/" + conv + "/properties?name=topic", "DELETE threads/" + conv + "/members/8:orgid:"} {
		p.set(k, "null")
	}
	r := call("conversations.rename", "channel", g, "name", "Projeto novo")
	if c, _ := r["channel"].(map[string]any); r["ok"] != true || c["name"] != "Projeto novo" {
		t.Errorf("rename: %v", r)
	}
	if r := call("conversations.rename", "channel", g, "name", "a:b"); r["ok"] != false {
		t.Error("Teams takes no colon in a name")
	}
	if r := call("conversations.invite", "channel", g, "users", ana); r["ok"] != true {
		t.Errorf("invite: %v", r)
	}
	if r := call("conversations.kick", "channel", g, "user", ana); r["ok"] != true || lastAsked(p) != "DELETE https://teams.cloud.microsoft/api/chatsvc/br/v1/threads/"+conv+"/members/8:orgid:ana" {
		t.Errorf("kick: %v, %s", r, lastAsked(p))
	}
	if r := call("conversations.leave", "channel", g); r["ok"] != true {
		t.Errorf("leave: %v", r)
	}
	if r := call("conversations.leave", "channel", dm); r["ok"] != false {
		t.Error("left a 1:1 chat")
	}
}

func TestForward(t *testing.T) {
	b, _, call := serveRemoteAs(t, true)
	dm := b.byConv[chatID]
	call("conversations.history", "channel", dm)
	link := "https://" + b.tenant.Domain + ".slack.com/archives/" + dm + "/p1700000002000000"
	content, _ := toTeams(nil, "veja isso\n<"+link+">", b.who, emojiText)
	got, _, _ := b.forwarded(context.Background(), chatID, content)
	if strings.Contains(got, "slack.com") || !strings.Contains(got, "<strong>Ana Modelo</strong>") || !strings.Contains(got, "oi") || !strings.Contains(got, "veja isso") || strings.Contains(got, "&lt;") {
		t.Errorf("%s", got)
	}
	if got, _, _ := b.forwarded(context.Background(), chatID, "<p>https://outra.slack.com/archives/C1/p1700000002000000</p>"); !strings.Contains(got, "outra.slack.com") {
		t.Errorf("touched a real Slack link: %s", got)
	}
}

func TestAllowedSettings(t *testing.T) {
	const h = "https://teams.cloud.microsoft"
	for _, c := range []struct {
		method, path string
		want         bool
	}{
		{"PUT", "/ups/amer/v1/me/forceavailability/", true},
		{"PUT", "/ups/amer/v1/me/publishnote", true},
		{"POST", "/ups/amer/v1/me/publishnote", false},
		{"PUT", "/ups/amer/v1/me/endpoints/", true},
		{"DELETE", "/ups/amer/v1/me/endpoints/", false},
		{"DELETE", "/ups/amer/v1/me/endpoints/00000000-0000-4000-8000-000000000000", true},
		{"PUT", "/ups/amer/v1/me/endpoints/00000000-0000-4000-8000-000000000000", false},
		{"POST", "/ups/amer/v1/me/reportmyactivity/", true},
		{"PUT", "/api/chatsvc/br/v1/threads/19%3Aa@thread.v2/members", true},
		{"DELETE", "/api/chatsvc/br/v1/threads/19%3Aa@thread.v2/members", false},
		{"DELETE", "/api/chatsvc/br/v1/threads/19%3Aa@thread.v2/members/8:orgid:x", true},
		{"DELETE", "/api/chatsvc/br/v1/threads/19%3Aa@thread.v2", false},
		{"PUT", "/api/chatsvc/br/v1/threads/48%3Anotes/members", false},
		{"PUT", "/api/chatsvc/br/v1/threads/19%3Aa@thread.v2/properties?name=picture", false},
	} {
		u, err := url.Parse(h + c.path)
		if err != nil {
			t.Fatal(err)
		}
		if got := allowedSettings(c.method, u); got != c.want {
			t.Errorf("%s %s: %v", c.method, c.path, got)
		}
	}
}

func first(s, _ string) string { return s }
