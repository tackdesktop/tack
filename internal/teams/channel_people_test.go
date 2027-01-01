package teams

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/demo"
)

const (
	aGroup  = "00000000-0000-0000-0000-0000000000a1"
	aTenant = "00000000-0000-0000-0000-0000000000b2"
	aFolder = "00000000-0000-0000-0000-0000000000c3" // a newer channel's own group
	anaOID  = "00000000-0000-0000-0000-0000000000d4"
	bobOID  = "00000000-0000-0000-0000-0000000000e5"
	meOID   = "00000000-0000-0000-0000-0000000000f6"
)

// privately is a team with a private channel of each kind, the viewer's role in
// them as said, and nobody else known.
func privately(t *testing.T, role string) (*Bridge, *fakePage, func(string, ...string) map[string]any, map[string]string) {
	t.Helper()
	b, p, call := serveRemoteAs(t, true)
	b.tenant.Self = "8:orgid:" + meOID
	b.remote.me.OID, b.remote.me.Tenant = meOID, aTenant
	b.umu.Lock()
	b.users[demo.SelfID] = User{MRI: b.tenant.Self, Name: "Alex Exemplo"}
	b.users["UANA"] = User{MRI: "8:orgid:" + anaOID, Name: "Ana Modelo"}
	b.users["UBOB"] = User{MRI: "8:orgid:" + bobOID, Name: "Bob Modelo"}
	b.users["UBOT"] = User{MRI: "28:bot", Name: "Robô"}
	b.umu.Unlock()
	p.roles(b, role)
	return b, p, call, map[string]string{"older": slackID("C", "19:old@thread.tacv2"), "newer": slackID("C", "19:new@thread.tacv2")}
}

func (p *fakePage) roles(b *Bridge, role string) { p.rolesIn(b, teamJSON, role) }

func (p *fakePage) rolesIn(b *Bridge, team, role string) {
	in := strings.Replace(team, `"groupId":"g"`, `"groupId":"`+aGroup+`"`, 1)
	in = strings.Replace(in, "EXTRA", `,{"id":"19:old@thread.tacv2","displayName":"Antigo","membershipType":"private","isFavorite":true`+role+`},
		{"id":"19:new@thread.tacv2","displayName":"Novo","membershipType":"private","isFavorite":true,"substrateGroupId":"`+aFolder+`"`+role+`},
		{"id":"19:sh@thread.tacv2","displayName":"Dividido","membershipType":"shared","isFavorite":true`+role+`}`, 1)
	p.set("/api/csa/amer/api/v3/teams/users/me", `{"teams":[`+in+`]}`)
	b.refreshChannels(context.Background())
}

func (p *fakePage) last() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.asked[len(p.asked)-1]
}

func allowedIn(call func(string, ...string) map[string]any, ch string) []string {
	var out []string
	r := call("permissions.info", "permissions", `["INVITE_TO_CHANNEL","ASSIGN_CHANNEL_MANAGER","REMOVE_FROM_PRIVATE_CHANNEL"]`, "channel_id", ch)
	for _, a := range r["allowed"].([]any) {
		out = append(out, a.(string))
	}
	return out
}

// An owner of a private channel changes who is in it and who manages it, in
// either of the services that keep them, and hears why when Teams says no.
func TestPrivateChannelPeople(t *testing.T) {
	_, p, call, chans := privately(t, `,"memberRole":2`)
	const old = "/beta/teams/19:t@thread.tacv2/channels/19:old@thread.tacv2/members"
	const new = "/templates/api/teams/" + aGroup + "/channels/OID:" + aFolder + "@" + aTenant + "/users"
	id := func(oid string) string { return "OID:" + oid + "@" + aTenant }
	for kind, ch := range chans {
		if got := allowedIn(call, ch); len(got) != 3 {
			t.Errorf("%s: the owner may %v", kind, got)
		}
		var did, sent string
		answer, status := "null", 200
		p.hook = func(method, u, body string, _ bool) (int, string) {
			if !strings.Contains(u, old) && !strings.Contains(u, new) {
				return 0, ""
			}
			_, at, _ := strings.Cut(u, "/channels/")
			did, sent = method+" "+at, body
			return status, answer
		}
		want := func(what string, r map[string]any, code, asked, body string) {
			t.Helper()
			if got, _ := r["error"].(string); got != code || (r["ok"] == true) != (code == "") {
				t.Errorf("%s, %s: %v, not %q", kind, what, r, code)
			}
			if did != asked || body != "" && !sameJSON(sent, body) {
				t.Errorf("%s, %s: asked %s with %s, not %s with %s", kind, what, did, sent, asked, body)
			}
			did, sent, answer, status = "", "", "null", 200
		}
		pick := func(older, newer string) string {
			if kind == "older" {
				return older
			}
			return newer
		}
		const o, n = "19:old@thread.tacv2/members", "OID:" + aFolder + "@" + aTenant + "/users"

		want("add", call("conversations.invite", "channel", ch, "users", "UANA,UBOB"), "",
			pick("PUT "+o, "POST "+n+"?forceSync=false"),
			pick(`{"value":[{"mri":"8:orgid:`+anaOID+`","role":1},{"mri":"8:orgid:`+bobOID+`","role":1}]}`, `{"users":[{"id":"`+id(anaOID)+`","role":1},{"id":"`+id(bobOID)+`","role":1}]}`))
		want("an app", call("conversations.invite", "channel", ch, "users", "UBOT"), RefusedGuest, "", "")
		want("make a manager", call("admin.roles.addMembers", "role_id", "Rl0A", "role_scopes", ch, "user_ids", "UANA"), "",
			pick("PATCH "+o+"/8:orgid:"+anaOID, "PATCH "+n+"?forceSync=false"),
			pick(`{"mri":"8:orgid:`+anaOID+`","role":"Admin"}`, `{"users":[{"id":"`+id(anaOID)+`","role":2}]}`))
		want("and no longer", call("admin.roles.removeMembers", "role_id", "Rl0A", "role_scopes", ch, "user_ids", "UANA"), "",
			pick("PATCH "+o+"/8:orgid:"+anaOID, "PATCH "+n+"?forceSync=false"),
			pick(`{"mri":"8:orgid:`+anaOID+`","role":"User"}`, `{"users":[{"id":"`+id(anaOID)+`","role":1}]}`))
		want("remove", call("conversations.kick", "channel", ch, "user", "UANA"), "", pick("DELETE "+o+"/8:orgid:"+anaOID, "DELETE "+n+"/"+id(anaOID)+"?forceSync=false"), "")

		// refusals: a status with a reason in it, and a success that isn't one
		status, answer = 400, `{"errorCode":"BadRequest","errors":[{"errorCode":"OperationDeniedAsMemberIsLastAdminInChannel","message":"x"}]}`
		want("the last manager", call("admin.roles.removeMembers", "role_id", "Rl0A", "role_scopes", ch, "user_ids", demo.SelfID), RefusedLastOwner,
			pick("PATCH "+o+"/8:orgid:"+meOID, "PATCH "+n+"?forceSync=false"), "")
		status, answer = 403, `{"message":"no"}`
		want("no right to", call("conversations.kick", "channel", ch, "user", "UBOB"), "restricted_action", pick("DELETE "+o+"/8:orgid:"+bobOID, "DELETE "+n+"/"+id(bobOID)+"?forceSync=false"), "")
		status, answer = 502, `null`
		want("no answer", call("conversations.kick", "channel", ch, "user", "UBOB"), refusedOther, pick("DELETE "+o+"/8:orgid:"+bobOID, "DELETE "+n+"/"+id(bobOID)+"?forceSync=false"), "")
		want("the other one too", call("conversations.kick", "channel", ch, "user", "UBOB"), "", pick("DELETE "+o+"/8:orgid:"+bobOID, "DELETE "+n+"/"+id(bobOID)+"?forceSync=false"), "")
		answer = pick(`{"value":{"updatedUsers":[{"resultCode":"Error","errorType":"UserNotFoundInSkypeTeam","value":{"mri":"8:orgid:`+bobOID+`"}}]}}`,
			`{"multipleStatus":[{"id":"`+id(bobOID)+`","status":404,"statusSubCode":"UserNotFoundInTeamRoster"}]}`)
		r := call("conversations.invite", "channel", ch, "users", "UANA,UBOB")
		want("one of two", r, RefusedNotInTeam, pick("PUT "+o, "POST "+n+"?forceSync=false"), "")
		left, _ := r["errors"].([]any)
		if len(left) != 1 || left[0].(map[string]any)["user"] != "UBOB" {
			t.Errorf("%s: left out %v", kind, left)
		}
		if members, _ := call("conversations.members", "channel", ch)["members"].([]any); slices.Contains(members, any("UBOB")) || !slices.Contains(members, any("UANA")) {
			t.Errorf("%s: with one refused it shows %v", kind, members)
		}
		answer = pick(`{"value":{"updatedUsers":[{"resultCode":2,"errorType":"UserAlreadyExists","value":{"mri":"8:orgid:`+bobOID+`"}}]}}`, `{}`)
		want("who was in it already", call("conversations.invite", "channel", ch, "users", "UBOB"), "", pick("PUT "+o, "POST "+n+"?forceSync=false"), "")
	}

	// one shared with other teams has another way in, which isn't here
	shared := slackID("C", "19:sh@thread.tacv2")
	p.hook = nil
	if r := call("conversations.invite", "channel", shared, "users", "UANA"); r["ok"] == true || len(allowedIn(call, shared)) != 0 {
		t.Errorf("a shared one: %v, may %v", r, allowedIn(call, shared))
	}
}

func sameJSON(a, b string) bool {
	var x, y any
	if json.Unmarshal([]byte(a), &x) != nil || json.Unmarshal([]byte(b), &y) != nil {
		return false
	}
	p, _ := json.Marshal(x)
	q, _ := json.Marshal(y)
	return string(p) == string(q)
}

// Who isn't an owner changes nothing, and nothing is asked of Teams for it; the
// role comes from the list or, where it isn't there, from who the owners are.
func TestPrivateChannelRole(t *testing.T) {
	b, p, call, chans := privately(t, `,"memberRole":1`)
	ch := chans["newer"]
	changes := func() int { return p.count("forceSync=false") }
	refused := func(what string) {
		t.Helper()
		for _, r := range []map[string]any{
			call("conversations.invite", "channel", ch, "users", "UANA"),
			call("conversations.kick", "channel", ch, "user", "UANA"),
			call("admin.roles.addMembers", "role_id", "Rl0A", "role_scopes", ch, "user_ids", "UANA"),
		} {
			if r["error"] != "restricted_action" {
				t.Errorf("%s: %v", what, r)
			}
		}
		if n := changes(); n != 0 || len(allowedIn(call, ch)) != 0 {
			t.Errorf("%s: %d requests, may %v", what, n, allowedIn(call, ch))
		}
		if team, whole, may := b.TeamOf(ch); team != "Time" || whole || may {
			t.Errorf("%s: %q %v %v", what, team, whole, may)
		}
	}
	refused("a member")

	var told []string
	b.OnRights(func(ch string) { told = append(told, ch) })
	p.roles(b, `,"memberRole":2`) // somebody made them one, elsewhere
	if !slices.Contains(told, ch) || len(allowedIn(call, ch)) != 3 {
		t.Errorf("made an owner: told of %v, may %v", told, allowedIn(call, ch))
	}
	if _, _, may := b.TeamOf(ch); !may {
		t.Error("an owner can't add people")
	}

	// giving it up
	told = nil
	p.set("PATCH /channels/OID:", "null")
	if r := call("admin.roles.removeMembers", "role_id", "Rl0A", "role_scopes", ch, "user_ids", demo.SelfID); r["ok"] != true || !slices.Contains(told, ch) || len(allowedIn(call, ch)) != 0 {
		t.Errorf("no longer an owner: %v, told of %v, may %v", r, told, allowedIn(call, ch))
	}
	if r := call("admin.roles.addMembers", "role_id", "Rl0B", "role_scopes", ch, "user_ids", "UANA"); r["ok"] == true {
		t.Error("another role went through")
	}

	// a list without the role
	b, p, call, chans = privately(t, "")
	ch = chans["newer"]
	refused("no list of owners")
	p.set("/v1/threads/19:new@thread.tacv2/members?", `{"members":[{"id":"8:orgid:`+anaOID+`","role":"Admin"},{"id":"8:orgid:`+meOID+`","role":"Admin"}]}`)
	if got := allowedIn(call, ch); len(got) != 3 {
		t.Errorf("among the owners: may %v", got)
	}
	p.roles(b, "") // the list again, still without it
	if _, _, may := b.TeamOf(ch); !may {
		t.Error("the list took it back")
	}

	// the app hears of a role the list doesn't say, whoever finds it out
	heard := make(chan string, 4)
	b.OnRights(func(ch string) { heard <- ch })
	p.set("/v1/threads/19:new@thread.tacv2/members?", `{"members":[{"id":"8:orgid:`+anaOID+`","role":"Admin"}]}`)
	p.set("POST /channels/OID:", "null")
	p.mu.Lock()
	p.hook = func(method, _, _ string, _ bool) (int, string) {
		if method == "POST" {
			return 403, "null"
		}
		return 0, ""
	}
	p.mu.Unlock()
	if r := call("conversations.invite", "channel", ch, "users", "UANA"); r["error"] != "restricted_action" {
		t.Errorf("no longer one of the owners: %v", r)
	}
	select {
	case got := <-heard:
		if got != ch || len(allowedIn(call, ch)) != 0 {
			t.Errorf("told of %s, may %v", got, allowedIn(call, ch))
		}
	case <-time.After(5 * time.Second):
		t.Error("nobody heard the role is gone")
	}
	b.setChannel(ch, func(c *channelInfo) { c.Role = roleUnknown })
	b.learnRole(ch, []string{b.tenant.Self})
	b.learnRole(ch, []string{b.tenant.Self})
	if n := len(heard); n != 1 {
		t.Errorf("found to be one of the owners: told %d times", n)
	}
}

// Of several people asked for, each is told apart: those Teams took are in the
// channel and no other is, whatever it answers of them together.
func TestPrivateChannelSeveral(t *testing.T) {
	const ana, bob = "8:orgid:" + anaOID, "8:orgid:" + bobOID
	for _, c := range []struct {
		name, asked string
		answer      func(people []string) (int, string)
		in          []string
		code        string
		left        []string
		requests    int
	}{
		{"an app among them", "UANA,UBOT", func([]string) (int, string) { return 200, "null" }, []string{"UANA"}, RefusedGuest, []string{"UBOT"}, 1},
		{"somebody unknown", "UNOBODY,UANA", func([]string) (int, string) { return 200, "null" }, []string{"UANA"}, RefusedGuest, []string{"UNOBODY"}, 1},
		{"one was in it", "UANA,UBOB", func(people []string) (int, string) {
			if slices.Contains(people, ana) {
				return 409, `{"errorCode":"UserAlreadyExists"}`
			}
			return 403, `{"errorCode":"MemberForbidden"}`
		}, []string{"UANA"}, RefusedGuest, []string{"UBOB"}, 3},
		{"one was in it, in a success", "UANA,UBOB", func(people []string) (int, string) {
			if slices.Contains(people, ana) {
				return 200, `{"errorCode":"UserAlreadyExists"}`
			}
			return 200, "null"
		}, []string{"UANA", "UBOB"}, "", nil, 3},
		{"one isn't in the team", "UANA,UBOB", func(people []string) (int, string) {
			if slices.Contains(people, bob) {
				return 404, `{"errorCode":"UserNotFoundInSkypeTeam"}`
			}
			return 200, "null"
		}, []string{"UANA"}, RefusedNotInTeam, []string{"UBOB"}, 3},
		{"a status each", "UANA,UBOB", func([]string) (int, string) {
			return 207, `{"multipleStatus":[{"id":"OID:` + anaOID + `@t","status":200,"statusSubCode":"Success"},{"id":"OID:` + bobOID + `@t","status":404,"statusSubCode":"UserNotFoundInTeamRoster"}]}`
		}, []string{"UANA"}, RefusedNotInTeam, []string{"UBOB"}, 1},
		{"a reason each", "UANA,UBOB,UBOT", func([]string) (int, string) {
			return 207, `{"multipleStatus":[{"id":"OID:` + anaOID + `@t","status":200},{"id":"OID:` + bobOID + `@t","status":404,"statusSubCode":"UserNotFoundInTeamRoster"}]}`
		}, []string{"UANA"}, refusedOther, []string{"UBOB", "UBOT"}, 1},
		{"none, and no reason", "UANA,UBOB", func([]string) (int, string) { return 502, "null" }, nil, refusedOther, []string{"UANA", "UBOB"}, 1},
	} {
		_, p, call, chans := privately(t, `,"memberRole":2`)
		for kind, ch := range chans {
			var asked atomic.Int32
			p.mu.Lock()
			p.hook = func(method, u, body string, _ bool) (int, string) {
				if !strings.Contains(u, "/channels/") || method == "GET" {
					return 0, ""
				}
				asked.Add(1)
				var people []string
				for _, m := range []string{ana, bob} {
					if strings.Contains(body, strings.TrimPrefix(m, "8:orgid:")) {
						people = append(people, m)
					}
				}
				return c.answer(people)
			}
			p.mu.Unlock()
			r := call("conversations.invite", "channel", ch, "users", c.asked)
			var left []string
			each, _ := r["errors"].([]any)
			for _, e := range each {
				left = append(left, e.(map[string]any)["user"].(string))
			}
			slices.Sort(left)
			if code, _ := r["error"].(string); code != c.code || (r["ok"] == true) != (c.code == "") || !slices.Equal(left, c.left) {
				t.Errorf("%s, %s: %v", c.name, kind, r)
			}
			members, _ := call("conversations.members", "channel", ch)["members"].([]any)
			for _, id := range []string{"UANA", "UBOB", "UBOT", "UNOBODY"} {
				if got, want := slices.Contains(members, any(id)), slices.Contains(c.in, id); got != want {
					t.Errorf("%s, %s: %s is shown in it: %v", c.name, kind, id, got)
				}
			}
			if n := int(asked.Load()); n != c.requests {
				t.Errorf("%s, %s: %d requests, not %d", c.name, kind, n, c.requests)
			}
		}
	}
}

// Of many, one that Teams refuses them all for is found in a few requests.
func TestPrivateChannelMany(t *testing.T) {
	b, p, call, chans := privately(t, `,"memberRole":2`)
	var users []string
	b.umu.Lock()
	for i := range addMost {
		id := fmt.Sprintf("UP%d", i)
		users = append(users, id)
		b.users[id] = User{MRI: fmt.Sprintf("8:orgid:00000000-0000-0000-0000-%012d", i), Name: id}
	}
	b.umu.Unlock()
	asked := 0
	p.mu.Lock()
	p.hook = func(method, u, body string, _ bool) (int, string) {
		if !strings.Contains(u, "/channels/") || method == "GET" {
			return 0, ""
		}
		asked++
		if strings.Contains(body, "-000000000007") {
			return 404, `{"errorCode":"UserNotFoundInSkypeTeam"}`
		}
		return 200, "null"
	}
	p.mu.Unlock()
	r := call("conversations.invite", "channel", chans["older"], "users", strings.Join(users, ","))
	each, _ := r["errors"].([]any)
	if r["error"] != RefusedNotInTeam || len(each) != 1 || each[0].(map[string]any)["user"] != "UP7" || asked > 12 {
		t.Errorf("%v, in %d requests", r, asked)
	}
}

// Somebody is out of a channel when Teams says so, or no longer lists them: not
// because it answered, nor still in because an earlier answer was lost.
func TestTakeOutOfPrivateChannel(t *testing.T) {
	b, p, call, chans := privately(t, `,"memberRole":2`)
	for kind, ch := range chans {
		c, _, _ := b.channel(ch)
		has := func() bool { return call("conversations.info", "channel", ch)["ok"] == true }
		answer, status, roster, listed := "", 0, 200, `{"members":[{"id":"8:orgid:`+meOID+`","role":"Admin"}]}`
		p.mu.Lock()
		p.hook = func(method, u, _ string, _ bool) (int, string) {
			switch {
			case method == "DELETE":
				return status, answer
			case strings.Contains(u, "/v1/threads/"+c.ID+"/members?"):
				return roster, listed
			}
			return 0, ""
		}
		p.mu.Unlock()
		for _, no := range []string{
			`{"value":{"updatedUsers":[{"resultCode":"Error","errorType":"OperationDeniedAsMemberIsLastAdminInChannel","value":{"mri":"8:orgid:` + meOID + `"}}]}}`,
			`{"multipleStatus":[{"id":"OID:` + meOID + `@t","status":400,"statusSubCode":"OperationDeniedAsMemberIsLastAdminInChannel"}]}`,
		} {
			status, answer = 200, no
			if r := call("conversations.leave", "channel", ch); r["error"] != RefusedLastOwner || !has() {
				t.Errorf("%s: refused in a success: %v", kind, r)
			}
		}
		const gone = `{"errorCode":"UserNotFoundInTeamRoster"}`
		status, answer = 404, gone
		if r := call("conversations.leave", "channel", ch); r["error"] != refusedOther || !has() {
			t.Errorf("%s: Teams still lists the viewer: %v", kind, r)
		}
		roster = 403 // it says the viewer is out, and nothing of anybody else
		if r := call("conversations.kick", "channel", ch, "user", "UANA"); r["error"] != refusedOther {
			t.Errorf("%s: with no list to tell: %v", kind, r)
		}
		roster = 200
		if r := call("conversations.kick", "channel", ch, "user", "UANA"); r["ok"] != true {
			t.Errorf("%s: somebody gone already: %v", kind, r)
		}
		status, answer = 504, "null"
		if r := call("conversations.leave", "channel", ch); r["error"] != refusedOther || !has() {
			t.Errorf("%s: no answer: %v", kind, r)
		}
		status, answer, roster, listed = 404, gone, 403, "null"
		if r := call("conversations.leave", "channel", ch); r["ok"] != true || has() {
			t.Errorf("%s: it had been done: %v", kind, r)
		}
	}
}

// A private channel is renamed and described by its owners, and deleted by them or
// the team's; in the team's open ones it is as the team says.
func TestPrivateChannelRights(t *testing.T) {
	const ask = `["RENAME_CHANNEL","DELETE_CHANNEL"]`
	for _, c := range []struct {
		role       string
		teamOwner  bool
		want, open string
	}{
		{`,"memberRole":2`, false, "DELETE_CHANNEL RENAME_CHANNEL", "RENAME_CHANNEL"},
		{`,"memberRole":1`, false, "", "RENAME_CHANNEL"},
		{`,"memberRole":1`, true, "DELETE_CHANNEL", "DELETE_CHANNEL RENAME_CHANNEL"},
	} {
		b, p, call, chans := privately(t, c.role)
		if c.teamOwner {
			p.rolesIn(b, strings.Replace(teamJSON, `"memberRole":1`, `"memberRole":2`, 1), c.role)
		}
		may := func(ch string) string {
			var out []string
			for _, a := range call("permissions.info", "permissions", ask, "channel_id", ch)["allowed"].([]any) {
				out = append(out, a.(string))
			}
			slices.Sort(out)
			return strings.Join(out, " ")
		}
		for kind, ch := range chans {
			if got := may(ch); got != c.want {
				t.Errorf("%s, %s, the team's owner %v: may %q, not %q", kind, c.role, c.teamOwner, got, c.want)
			}
		}
		if got := may(slackID("C", "19:x@thread.tacv2")); got != c.open {
			t.Errorf("an open one, the team's owner %v: may %q, not %q", c.teamOwner, got, c.open)
		}
		if c.want == "" {
			continue
		}
		p.set("DELETE /channels/", "null")
		for kind, ch := range chans {
			want := "/beta/teams/19:t@thread.tacv2/channels/19:old@thread.tacv2"
			if kind == "newer" {
				want = "/templates/api/teams/" + aGroup + "/channels/OID:" + aFolder + "@" + aTenant + "?forceSync=false"
			}
			if r := call("conversations.delete", "channel", ch); r["ok"] != true || !strings.HasPrefix(p.last(), "DELETE ") || !strings.HasSuffix(p.last(), want) {
				t.Errorf("%s: delete: %v, asked %s", kind, r, p.last())
			}
			b.refreshChannels(context.Background())
			if call("conversations.info", "channel", ch)["ok"] == true {
				t.Errorf("%s: Teams' old list brought it back", kind)
			}
		}
	}
}

// Leaving a private channel is for good, as the app says before it happens; the
// others are only hidden. What Teams still lists for a while stays gone.
func TestLeavePrivateChannel(t *testing.T) {
	b, p, call, chans := privately(t, `,"memberRole":1`)
	has := func(ch string) bool { return call("conversations.info", "channel", ch)["ok"] == true }
	var left atomic.Int32
	p.hook = func(method, u, _ string, _ bool) (int, string) {
		if method != "DELETE" || !strings.Contains(u, meOID) {
			return 0, ""
		}
		if left.Add(1) == 1 {
			return 400, `{"errorCode":"OperationDeniedLastMemberRemovalFromOwnerlessPrivateChannelNotSupported"}`
		}
		return 204, "null"
	}
	for kind, ch := range chans {
		left.Store(0)
		if r := call("conversations.leave", "channel", ch); r["error"] != RefusedLastPerson || !has(ch) {
			t.Errorf("%s: refused, %v", kind, r)
		}
		if r := call("conversations.leave", "channel", ch); r["ok"] != true || has(ch) {
			t.Errorf("%s: %v, still there: %v", kind, r, has(ch))
		}
		b.refreshChannels(context.Background())
		if has(ch) {
			t.Errorf("%s: Teams' old list brought it back", kind)
		}
	}
	left.Store(1)
	p.set("PUT /properties?name=favorite", "null")
	p.set("/v1/users/ME/conversations/19:sh@thread.tacv2?view", `{"memberProperties":{"explicitlyAdded":true},"properties":{}}`)
	shared := slackID("C", "19:sh@thread.tacv2")
	if r := call("conversations.leave", "channel", shared); r["ok"] != true || left.Load() != 1 || !has(shared) {
		t.Errorf("a shared one: %v, left %d times", r, left.Load())
	}
}

func TestPeopleRules(t *testing.T) {
	const mt = "https://teams.cloud.microsoft/api/mt/amer/beta/teams/19%3At%40thread.tacv2/channels/19%3An%40thread.tacv2"
	const fabric = "https://teams.cloud.microsoft/fabric/amer/templates/api/teams/" + aGroup + "/channels/"
	ch, ana := url.QueryEscape("OID:"+aFolder+"@"+aTenant), url.QueryEscape("OID:"+anaOID+"@"+aTenant)
	for raw, want := range map[string]bool{
		"PUT " + mt + "/members":                                       true,
		"DELETE " + mt + "/members":                                    false,
		"PATCH " + mt + "/members":                                     false,
		"DELETE " + mt + "/members/8:orgid:" + anaOID:                  true,
		"PATCH " + mt + "/members/8:orgid:" + anaOID:                   true,
		"PUT " + mt + "/members/8:orgid:" + anaOID:                     false,
		"DELETE " + mt + "/members/28:bot":                             false,
		"DELETE " + mt + "/members/8:orgid:" + anaOID + "?x=1":         false,
		"POST " + fabric + ch + "/users?forceSync=false":               true,
		"PATCH " + fabric + ch + "/users?forceSync=false":              true,
		"DELETE " + fabric + ch + "/users?forceSync=false":             false,
		"DELETE " + fabric + ch + "/users/" + ana + "?forceSync=false": true,
		"DELETE " + fabric + ch + "/users/" + ana:                      false,
		"POST " + fabric + ch + "/users/" + ana + "?forceSync=false":   false,
		"POST " + fabric + ch + "/linkedTeams?forceSync=false":         false,
		"DELETE " + fabric + ch + "?forceSync=false":                   true, // the channel: its owner asked
		"DELETE " + fabric + "?forceSync=false":                        false,
	} {
		method, u, _ := strings.Cut(raw, " ")
		if got := (&Remote{}).allowedWrite(method, u); got != want {
			t.Errorf("%s: %v", raw, got)
		}
	}
}

// A refusal keeps its status, and has the reason only when it is one.
func TestWithReason(t *testing.T) {
	st := statusError{"x", 403}
	for body, want := range map[string]string{
		`{"errorCode":"Forbidden"}`: "Forbidden", `{"errorCode":"BadRequest","errors":[{"errorCode":"InvalidSku"}]}`: "InvalidSku",
		`{"errorCode":911}`: "", `{"errorCode":"ana modelo"}`: "", `null`: "", `"x"`: "", ``: "", `{"errors":"x"}`: "",
	} {
		err := withReason(st, json.RawMessage(body))
		if !isStatus(err, 403) || refusalCode(err) != want || !errors.As(err, new(statusError)) {
			t.Errorf("%s: %v, %q", body, err, refusalCode(err))
		}
	}
}

// Who was brought back to a channel doesn't wait for the next reading of the list.
func TestBackInPrivateChannel(t *testing.T) {
	b, p, _, chans := privately(t, `,"memberRole":1`)
	ch := chans["older"]
	c, _, _ := b.channel(ch)
	b.forget(ch)
	if b.backByNow() {
		t.Error("at once")
	}
	b.umu.Lock()
	b.dropped[c.ID] = time.Now().Add(-goneFor)
	b.umu.Unlock()
	p.mu.Lock()
	p.hook = func(_, u, _ string, _ bool) (int, string) {
		if strings.Contains(u, "/teams/users/me") {
			return 502, "null"
		}
		return 0, ""
	}
	p.mu.Unlock()
	b.refreshChannels(context.Background())
	if !b.backByNow() {
		t.Error("a list that didn't come isn't asked for again")
	}
	p.mu.Lock()
	p.hook = nil
	p.mu.Unlock()
	b.refreshChannels(context.Background())
	if b.backByNow() {
		t.Error("the list came and is asked for again")
	}
	if _, _, ok := b.channel(ch); !ok {
		t.Error("not back")
	}
}
