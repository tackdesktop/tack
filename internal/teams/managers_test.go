package teams

import (
	"slices"
	"testing"
)

// Who manages a channel is its team's owners, or a private channel's own. Only
// the private one's are changed here, by one of them.
func TestChannelManagers(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	b.umu.Lock()
	hidden := slackID("C", "19:x@thread.tacv2")
	c := b.chans[hidden]
	team := b.tenant.Teams[c.team].ID
	b.umu.Unlock()
	p.set("/v1/threads/"+team+"/members?", `{"members":[{"id":"8:orgid:ana","role":"Admin"}]}`)
	p.set("/v1/threads/19:x@thread.tacv2/members?", `{"members":[{"id":"8:orgid:me","role":"Admin"}]}`)
	who := func(ch string) (out []string) {
		r := call("admin.roles.entity.listAssignments", "entity_id", ch, "reason", "fetch-channel-managers")
		as, _ := r["role_assignments"].([]any)
		for _, a := range as {
			for _, u := range a.(map[string]any)["users"].([]any) {
				out = append(out, u.(string))
			}
		}
		return
	}
	if got := who(hidden); !slices.Equal(got, []string{b.userID("8:orgid:ana")}) {
		t.Errorf("a channel of the team is managed by %v; asked %v", got, p.asked)
	}
	if n := p.count("selectMemberRoles=Admin"); n != 1 {
		t.Errorf("asked for the owners %d times", n)
	}
	if r := call("permissions.info", "permissions", `["ASSIGN_CHANNEL_MANAGER"]`, "channel_id", hidden); len(r["allowed"].([]any)) != 0 {
		t.Errorf("offers to change a team's owners: %v", r)
	}
	if r := call("admin.roles.addMembers", "role_id", "Rl0A", "role_scopes", hidden, "user_ids", b.userID("8:orgid:ana")); r["ok"] == true {
		t.Error("looks as if an owner was added to the team")
	}
	private := hidden
	b.setChannel(private, func(c *channelInfo) { c.Private = true })
	if got := who(private); !slices.Equal(got, []string{b.userID("8:orgid:me")}) {
		t.Errorf("a private channel is managed by %v", got)
	}
	if got := who("D0NADA"); len(got) != 0 {
		t.Errorf("a chat is managed by %v", got)
	}
	if r := call("admin.roles.addMembers", "role_id", "Rl0A", "entity_ids", hidden, "user_ids", b.userID("8:orgid:ana")); r["ok"] == true {
		t.Error("looks as if a manager was added")
	}
	if r := call("permissions.info", "permissions", `["ASSIGN_CHANNEL_MANAGER"]`, "channel_id", private); len(r["allowed"].([]any)) != 1 {
		t.Errorf("doesn't offer to change a private channel's: %v", r)
	}
}
