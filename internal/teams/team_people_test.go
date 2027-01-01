package teams

import (
	"context"
	"strings"
	"testing"
)

// Adding someone to an open channel adds them to the team: only its owner
// can, and only from where that is said.
func TestAddToTeam(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	const put = "PUT /beta/teams/19:t@thread.tacv2/bulkUpdateRoledMembers"
	b.umu.Lock()
	b.users["UANA"] = User{MRI: "8:orgid:ana", Name: "Ana Modelo"}
	b.users["UBOT"] = User{MRI: "28:bot", Name: "Robô"}
	b.umu.Unlock()
	ch := slackID("C", "19:x@thread.tacv2")
	owner := func(extra string) {
		p.set("/api/csa/amer/api/v3/teams/users/me", `{"teams":[`+strings.Replace(strings.Replace(teamJSON, `"memberRole":1`, `"memberRole":2`, 1), "EXTRA", extra, 1)+`]}`)
		b.refreshChannels(context.Background())
	}
	add := func(ch, who string) bool {
		return call("conversations.invite", "channel", ch, "users", who, "whole_team", "true")["ok"] == true
	}

	p.set(put, `{}`)
	p.teams("")
	b.refreshChannels(context.Background())
	if team, whole, may := b.TeamOf(ch); team != "Time" || !whole || may || add(ch, "UANA") {
		t.Errorf("a member added someone: %q %v", team, may)
	}
	owner(`,{"id":"19:p@thread.tacv2","displayName":"Privado","membershipType":"private"}`)
	if team, whole, may := b.TeamOf(ch); team != "Time" || !whole || !may {
		t.Errorf("an owner: %q %v", team, may)
	}
	if call("conversations.invite", "channel", ch, "users", "UANA")["ok"] == true {
		t.Error("added without saying it is the whole team")
	}
	if add(slackID("C", "19:p@thread.tacv2"), "UANA") || add(ch, "UBOT") {
		t.Error("a private channel, or an app, went through")
	}
	if n := p.count("bulkUpdateRoledMembers"); n != 0 {
		t.Fatalf("%d requests before one was due", n)
	}
	if !add(ch, "UANA") {
		t.Fatal("not added")
	}
	p.mu.Lock()
	last := p.sent[len(p.sent)-1]
	p.mu.Unlock()
	if !strings.Contains(last, `"mri":"8:orgid:ana"`) || !strings.Contains(last, `"role":0`) || !strings.Contains(last, `"groupId":"g"`) {
		t.Errorf("sent %s", last)
	}
	for answer, want := range map[string]bool{
		`{"value":{"updatedUsers":[{"resultCode":2,"errorType":"UserAlreadyExists"}]}}`: true,
		`{"value":{"updatedUsers":[{"resultCode":2,"errorType":"GuestsNotAllowed"}]}}`:  false,
		`{"value":{"updatedUsers":[{"resultCode":"Error","errorType":"x"}]}}`:           false,
		`{"errorCode":"Nope"}`: false,
	} {
		p.set(put, answer)
		if got := add(ch, "UANA"); got != want {
			t.Errorf("%s: %v", answer, got)
		}
	}
	if team, _, may := b.TeamOf("GGROUP"); team != "" || !may {
		t.Errorf("a group chat: %q %v", team, may)
	}
}
