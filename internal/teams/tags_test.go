package teams

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/some-du6e/clack/internal/demo"
)

const teamID = "19:t@thread.tacv2"

func withTags(t *testing.T) (*Bridge, *fakePage, func(string, ...string) map[string]any) {
	b, p, call := serveRemoteAs(t, true)
	p.set("/teams/"+teamID+"/tagCards", `{"tagCards":[
		{"tagId":"abc123xyz","tagName":"Plantão da Loja","memberCount":3,"currentMemberIsPartOfTag":true,"memberIds":["8:orgid:ana"]},
		{"tagId":"def456uvw","tagName":"deploys","memberCount":1,"memberIds":["8:orgid:ana"]},
		{"tagId":"","tagName":"sem id"}],"continuationToken":""}`)
	p.set("/teams/"+teamID+"/tags/abc123xyz/members", `{"members":[{"memberId":"8:orgid:ana"},{"memberId":"8:orgid:bia"},{"memberId":"8:orgid:me"}]}`)
	b.Tags(context.Background())
	return b, p, call
}

func rich(els string) json.RawMessage {
	return json.RawMessage(`[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[` + els + `]}]}]`)
}

// A team's tags are the workspace's groups: any name, everybody in them, and
// whether the viewer is.
func TestTags(t *testing.T) {
	b, _, call := withTags(t)
	list, _ := call("usergroups.list")["usergroups"].([]any)
	var handles []string
	for _, g := range list {
		handles = append(handles, g.(map[string]any)["handle"].(string))
	}
	if !slices.Equal(handles, []string{"plantao-da-loja", "deploys"}) {
		t.Fatalf("groups %v", handles)
	}
	id := tagID(teamID, "abc123xyz")
	people, _ := call("usergroups.users.list", "usergroup", id)["users"].([]any)
	if len(people) != 3 {
		t.Errorf("%d people in the group", len(people))
	}
	mine, _ := call("usergroups.membership")["usergroups"].([]any)
	if len(mine) != 1 || mine[0] != id {
		t.Errorf("my groups: %v", mine)
	}
	// a new list of teams doesn't lose them
	b.applyTeams([]Team{{ID: teamID, Name: "Time", Channels: []Channel{{ID: teamID, Name: "General"}}}})
	if len(b.groups()) != 2 {
		t.Error("the groups went with a refresh of the channels")
	}
}

// Two teams' tags with one name are told apart.
func TestTagsSameName(t *testing.T) {
	b := New(Tenant{Self: "8:orgid:me", Teams: []Team{{ID: "19:a", Name: "Loja", Tags: []Tag{{ID: "1", Name: "Devs"}}}, {ID: "19:b", Name: "Site", Tags: []Tag{{ID: "1", Name: "devs"}, {ID: "2", Name: "QA"}}}}}, nil)
	var got []string
	for _, g := range b.groups() {
		got = append(got, g.Group.Handle)
	}
	if !slices.Equal(got, []string{"devs-loja", "devs-site", "qa"}) {
		t.Errorf("%v", got)
	}
}

// What each of Slack's mentions becomes, and that none goes missing.
func TestMentionsOut(t *testing.T) {
	b, _, _ := withTags(t)
	b.remote.me.Tenant = "tenant"
	ch, _ := b.idOf(teamID)
	dm, _ := b.idOf(chatID)
	group := tagID(teamID, "abc123xyz")
	b.link("G0GRUPO", "19:g@thread.v2", []string{demo.SelfID, b.userID("8:orgid:ana")})
	for _, c := range []struct{ in, el, kind, mri, text string }{
		{ch, `{"type":"usergroup","usergroup_id":"` + group + `"}`, "tag", "abc123xyz", "Plantão da Loja"},
		{ch, `{"type":"broadcast","range":"channel"}`, "channel", teamID, "General"},
		{ch, `{"type":"broadcast","range":"here"}`, "channel", teamID, "General"},
		{ch, `{"type":"broadcast","range":"everyone"}`, "team", teamID, "Time"},
		{"G0GRUPO", `{"type":"broadcast","range":"here"}`, "everyone", "19:g@thread.v2", "Everyone"},
		{"G0GRUPO", `{"type":"usergroup","usergroup_id":"` + group + `"}`, "person", "8:orgid:ana", "@Plantão da Loja ("},
		{dm, `{"type":"broadcast","range":"channel"}`, "", "", "@channel"},
		{dm, `{"type":"channel","channel_id":"` + ch + `"}`, "", "", `/l/channel/19:t@thread.tacv2/`},
		{dm, `{"type":"channel","channel_id":"C0SUMIU"}`, "", "", "#canal"},
		{dm, `{"type":"usergroup","usergroup_id":"S0SUMIU"}`, "", "", "@grupo"},
		{dm, `{"type":"date","timestamp":1,"format":"{date}","fallback":"amanhã"}`, "", "", "amanhã"},
	} {
		text, ms := toTeams(rich(`{"type":"text","text":"oi "},`+c.el), "", b.whoIn(c.in), b.emojiHTML)
		kind, mri := "", ""
		if len(ms) > 0 {
			kind, mri = ms[0].MentionType, ms[0].MRI
		}
		if !strings.Contains(text, c.text) || kind != c.kind || mri != c.mri || len(ms) > 1 {
			t.Errorf("%s went out as %s with %+v", c.el, text, ms)
		}
	}
}

// What Teams' own come in as.
func TestMentionsIn(t *testing.T) {
	b, _, _ := withTags(t)
	ch, _ := b.idOf(teamID)
	for _, c := range []struct{ kind, mri, conv, want string }{
		{"tag", "abc123xyz", teamID, "<!subteam^" + tagID(teamID, "abc123xyz") + ">"},
		{"channel", teamID, teamID, "<!channel>"},
		{"channel", teamID, chatID, "<#" + ch + ">"},
		{"team", teamID, teamID, "<!everyone>"},
		{"everyone", chatID, chatID, "<!everyone>"},
		{"person", "8:orgid:ana", chatID, "<@" + b.userID("8:orgid:ana") + ">"},
		{"tag", "outra", teamID, "@Nome"},
	} {
		raw, _ := json.Marshal([]Mention{{ItemID: 0, MRI: c.mri, MentionType: c.kind}})
		var m rawMessage
		prop, _ := json.Marshal(string(raw))
		m = rawMessage{ID: "1700000009000", From: "8:orgid:ana", MessageType: "RichText/Html", ConversationLink: "https://x/conversations/" + c.conv + ";messageid=1700000009000",
			Content: `<p>oi <span itemscope="" itemtype="` + mentionType + `" itemid="0">Nome</span></p>`, Properties: map[string]json.RawMessage{"mentions": prop}}
		got, _, _, ok := b.translate(m)
		if !ok || !strings.Contains(got.Text, c.want) {
			t.Errorf("%s of %s came in as %q", c.kind, c.mri, got.Text)
		}
	}
}
