package teams

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"testing"
)

const teamJSON = `{"id":"19:t@thread.tacv2","displayName":"Time","memberRole":1,"teamSiteInformation":{"groupId":"g"},
	"teamSettings":{"createTopic":true,"updateTopic":true,"deleteTopic":false},"channels":[
	{"id":"19:t@thread.tacv2","displayName":"General","isGeneral":true},
	{"id":"19:x@thread.tacv2","displayName":"Escondido","isFavorite":false}EXTRA]}`

func (p *fakePage) teams(extra string) {
	p.set("/api/csa/amer/api/v3/teams/users/me", `{"teams":[`+strings.Replace(teamJSON, "EXTRA", extra, 1)+`]}`)
}

func names(r map[string]any) (member, other []string) {
	items, _ := r["items"].([]any)
	for _, i := range items {
		c := i.(map[string]any)
		if c["is_member"] == true {
			member = append(member, c["name"].(string))
		} else {
			other = append(other, c["name"].(string))
		}
	}
	return
}

func TestChannels(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	in, out := names(call("search.modules.channels", "query", ""))
	if !slices.Equal(in, []string{"general"}) || !slices.Equal(out, []string{"escondido"}) {
		t.Fatalf("the browser lists %v and %v", in, out)
	}
	hidden := slackID("C", "19:x@thread.tacv2")
	card := func(ch string) bool { // Slack's, in a channel just joined
		r := call("megaphone.notifications.list", "event", `{"type":"REQUEST_SPACES","spaces":["message_input","generic_new_badge"]}`, "channel_id", ch)
		n, _ := r["notifications"].(map[string]any)["message_input"].(map[string]any)
		return n["name"] == "education_channel_join_banner"
	}

	// joining shows it in Teams; a refusal changes nothing
	if r := call("conversations.join", "channel", hidden); r["error"] != "restricted_action" {
		t.Errorf("a refused join: %v", r)
	}
	if in, _ := names(call("search.modules.channels", "query", "")); len(in) != 1 {
		t.Errorf("after a refusal: %v", in)
	}
	if card("") || card(hidden) {
		t.Error("welcomed to a channel it didn't join")
	}
	p.set("/v1/users/ME/conversations/19:x@thread.tacv2?view", `{"memberProperties":{},"properties":{}}`)
	p.set("PUT /v1/threads/19:x@thread.tacv2/members/", "null")
	p.set("PUT /v1/users/ME/conversations/19:x@thread.tacv2/properties", "null")
	if r := call("conversations.join", "channel", hidden); r["ok"] != true {
		t.Fatalf("join: %v", r)
	}
	if in, _ := names(call("search.modules.channels", "query", "")); len(in) != 2 {
		t.Errorf("after joining: %v", in)
	}
	if p.count("name=favorite&requirePermanentJoinedState=true") != 1 || p.count("/members/8:orgid:me") != 2 {
		t.Errorf("asked %v", p.asked)
	}
	if !card("") || !card(hidden) || card(slackID("C", "19:general@thread.tacv2")) {
		t.Error("the card is in the channel just joined, and there alone")
	}
	call("megaphone.setNotificationAsSeen", "notification", "education_channel_join_banner", "action", "impression", "channel_id", hidden)
	if !card(hidden) {
		t.Error("looking at it took it away")
	}
	call("megaphone.setNotificationAsSeen", "notification", "education_channel_join_banner", "action", "dismiss", "channel_id", hidden)
	if card("") || card(hidden) {
		t.Error("closed, it came back")
	}
	if r := call("conversations.leave", "channel", hidden); r["ok"] != true {
		t.Errorf("leave: %v", r)
	}
	if in, _ := names(call("search.modules.channels", "query", "")); len(in) != 1 {
		t.Errorf("after leaving: %v", in)
	}

	// no rights here yet
	if r := call("conversations.create", "name", "novo"); r["error"] != "restricted_action" {
		t.Errorf("created without the right: %v", r)
	}
	p.teams("")
	b.refreshChannels(context.Background())
	if pl := b.Places(); len(pl) != 1 || !pl[0].Public || pl[0].Private {
		t.Fatalf("places: %+v", pl)
	}
	if r := call("conversations.create", "name", "a/b"); r["error"] != "invalid_name_specials" {
		t.Errorf("a bad name: %v", r)
	}
	p.set("POST /beta/teams/19:t@thread.tacv2/channels", "{}")
	p.teams(`,{"id":"19:n@thread.tacv2","displayName":"novo","isFavorite":true}`)
	r := call("conversations.create", "name", "novo", "place", b.Places()[0].ID)
	made, _ := r["channel"].(map[string]any)
	if r["ok"] != true || made["name"] != "novo" || made["is_member"] != true {
		t.Fatalf("create: %v", r)
	}
	id := made["id"].(string)
	if r := call("conversations.create", "name", "novo"); r["error"] != "name_taken" {
		t.Errorf("the same name again: %v", r)
	}

	// what the team lets a member do
	may := func(ch string) string { return strings.Join(b.May(ch), " ") }
	if m := may(id); !strings.Contains(m, "RENAME_CHANNEL") || strings.Contains(m, "DELETE_CHANNEL") {
		t.Errorf("may: %s", m)
	}
	if m := may(slackID("C", "19:t@thread.tacv2")); strings.Contains(m, "RENAME") {
		t.Errorf("the first channel can't be renamed: %s", m)
	}
	p.set("PATCH /beta/teams/19:t@thread.tacv2/channels/19:n@thread.tacv2", `{"errorCode":"Nope"}`)
	if r := call("conversations.rename", "channel", id, "name", "outro"); r["ok"] == true {
		t.Error("a refusal inside a success passed for one")
	}
	p.set("PATCH /beta/teams/19:t@thread.tacv2/channels/19:n@thread.tacv2", `{}`)
	if r := call("conversations.rename", "channel", id, "name", "outro"); r["ok"] != true {
		t.Errorf("rename: %v", r)
	}
	if r := call("conversations.setTopic", "channel", id, "topic", "para que serve"); r["ok"] != true {
		t.Errorf("topic: %v", r)
	}
	if r := call("conversations.delete", "channel", id); r["ok"] == true {
		t.Error("deleted without the right")
	}

	// renamed, hidden and deleted elsewhere
	p.teams(`,{"id":"19:n@thread.tacv2","displayName":"terceiro","isFavorite":false}`)
	b.refreshChannels(context.Background())
	if _, out := names(call("search.modules.channels", "query", "")); !slices.Contains(out, "terceiro") {
		t.Errorf("hidden elsewhere: %v", out)
	}
	p.teams("")
	b.refreshChannels(context.Background())
	if _, out := names(call("search.modules.channels", "query", "terceiro")); len(out) != 0 {
		t.Errorf("deleted elsewhere: %v", out)
	}
	p.set("/api/csa/amer/api/v3/teams/users/me", `{"teams":[]}`)
	b.refreshChannels(context.Background())
	if in, _ := names(call("search.modules.channels", "query", "")); len(in) != 1 {
		t.Errorf("an empty answer emptied the list: %v", in)
	}
}

func TestChannelRules(t *testing.T) {
	const base = "https://teams.cloud.microsoft"
	for raw, want := range map[string]bool{
		"POST " + base + "/api/mt/amer/beta/teams/19%3At%40thread.tacv2/channels":                                         true,
		"DELETE " + base + "/api/mt/amer/beta/teams/19%3At%40thread.tacv2/channels/19%3An%40thread.tacv2":                 true,
		"DELETE " + base + "/api/mt/amer/beta/teams/19%3At%40thread.tacv2":                                                false,
		"PUT " + base + "/api/mt/amer/beta/teams/19%3At%40thread.tacv2/members":                                           false,
		"PUT " + base + "/api/mt/amer/beta/teams/19%3At%40thread.tacv2/bulkUpdateRoledMembers":                            true,
		"DELETE " + base + "/api/mt/amer/beta/teams/19%3At%40thread.tacv2/bulkUpdateRoledMembers":                         false,
		"POST " + base + "/fabric/amer/templates/api/teams/00000000-0000-0000-0000-000000000000/channels?forceSync=false": true,
		"PATCH " + base + "/fabric/amer/templates/api/teams/00000000-0000-0000-0000-000000000000/channels/" + url.QueryEscape("OID:00000000-0000-0000-0000-000000000001@00000000-0000-0000-0000-000000000002") + "?forceSync=false": true,
		"DELETE " + base + "/fabric/amer/templates/api/teams/00000000-0000-0000-0000-000000000000":                                                                                                                                  false,
		"PUT " + base + "/api/chatsvc/amer/v1/users/ME/conversations/19%3An%40thread.tacv2/properties?name=favorite":                                                                                                                true,
		"PUT " + base + "/api/chatsvc/amer/v1/users/ME/conversations/19%3An%40thread.tacv2/properties?name=retention":                                                                                                               false,
	} {
		method, u, _ := strings.Cut(raw, " ")
		if got := (&Remote{}).allowedWrite(method, u); got != want {
			t.Errorf("%s: %v", raw, got)
		}
	}
}

func TestChannelNames(t *testing.T) {
	got := channelNames([]Team{
		{Name: "Um", Channels: []Channel{{ID: "1", Name: "Geral"}, {ID: "2", Name: "Avisos"}}},
		{Name: "Dois", Channels: []Channel{{ID: "3", Name: "Geral", Hidden: true}, {ID: "4", Name: "Avisos"}}}})
	for id, want := range map[string]string{"1": "geral", "2": "um-avisos", "3": "dois-geral", "4": "dois-avisos"} {
		if got[id] != want {
			t.Errorf("%s: %q, not %q", id, got[id], want)
		}
	}
}
