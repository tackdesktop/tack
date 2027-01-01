package teams

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/some-du6e/clack/internal/slack"
)

func event(kind, content string) rawMessage {
	return rawMessage{ID: "1700000005000", MessageType: "ThreadActivity/" + kind, Content: content, From: "19:x@thread.v2", ConversationLink: "https://x/v1/users/ME/conversations/" + chatID}
}

// Who came, who brought them, a new name and a new description are Slack's own
// messages for it.
func TestEvents(t *testing.T) {
	b, _, _ := serveRemoteAs(t, true)
	ana := b.userID("8:orgid:ana")
	change, _ := json.Marshal(obj{"user": "8:orgid:ana", "oldValue": "antigo", "newValue": "novo & bom"})
	cleared, _ := json.Marshal(obj{"user": "8:orgid:ana", "oldValue": "antigo", "newValue": ""})
	for _, c := range []struct {
		name string
		raw  rawMessage
		want slack.Message // its Text is a part of the text; empty Subtype: it isn't shown
	}{
		{"brought in", event("AddMember", "<addmember><initiator>8:orgid:ana</initiator><target>8:orgid:bia</target></addmember>"), slack.Message{Subtype: "channel_join", User: b.userID("8:orgid:bia"), Inviter: ana, Text: "entrou"}},
		{"came by themself", event("AddMember", "<addmember><initiator>8:orgid:ana</initiator><target>8:orgid:ana</target></addmember>"), slack.Message{Subtype: "channel_join", User: ana, Text: "entrou"}},
		{"brought by nobody known", event("AddMember", "<addmember><initiator>8:orgid:sistema</initiator><target>8:orgid:ana</target></addmember>"), slack.Message{Subtype: "channel_join", User: ana, Text: "entrou"}},
		{"left", event("DeleteMember", "<deletemember><initiator>8:orgid:ana</initiator><target>8:orgid:bia</target></deletemember>"), slack.Message{Subtype: "channel_leave", User: b.userID("8:orgid:bia"), Text: "saiu"}},
		{"a group's name", event("TopicUpdate", "<topicupdate><initiator>8:orgid:ana</initiator><value>Obra &amp; cia</value></topicupdate>"), slack.Message{Subtype: "channel_name", User: ana, NewName: "Obra & cia", Text: "Obra &amp; cia"}},
		{"a group's name taken out", event("TopicUpdate", "<topicupdate><initiator>8:orgid:ana</initiator><value></value></topicupdate>"), slack.Message{}},
		{"a channel's name", event("TopicTopicUpdated", string(change)), slack.Message{Subtype: "channel_name", User: ana, OldName: "antigo", NewName: "novo & bom", Text: "novo &amp; bom"}},
		{"a description", event("TopicDescriptionUpdated", string(change)), slack.Message{Subtype: "channel_purpose", User: ana, Purpose: "novo &amp; bom", Text: "novo &amp; bom"}},
		{"a description taken out", event("TopicDescriptionUpdated", string(cleared)), slack.Message{Subtype: "channel_purpose", User: ana}},
		{"broken", event("TopicDescriptionUpdated", "{"), slack.Message{}},
		{"of an app", event("AddMember", "<addmember><target>28:bot</target></addmember>"), slack.Message{}},
	} {
		m, _, _, ok := b.translate(c.raw)
		if w := c.want; ok != (w.Subtype != "") || m.Subtype != w.Subtype || ok && (m.User != w.User || m.Inviter != w.Inviter || m.OldName != w.OldName || m.NewName != w.NewName || m.Purpose != w.Purpose || !strings.Contains(m.Text, w.Text)) {
			t.Errorf("%s: %v %+v", c.name, ok, m)
		}
	}
}

// Several people at once are a message each, as in Slack, before the one that
// Teams has.
func TestEventOfSeveral(t *testing.T) {
	b, _, call := serveRemoteAs(t, true)
	ch := b.byConv[chatID]
	call("conversations.history", "channel", ch)
	people := event("AddMember", "<addmember><initiator>8:orgid:ana</initiator><target>8:orgid:bia</target><target>8:orgid:caio</target><target>8:orgid:bia</target><target>28:bot</target><target>8:orgid:duda</target></addmember>")
	check := func(how string) {
		t.Helper()
		var who, at []string
		ms := call("conversations.history", "channel", ch)["messages"].([]any)
		for _, m := range ms {
			if m := m.(map[string]any); m["subtype"] == "channel_join" {
				who, at = append(who, m["user"].(string)), append(at, m["ts"].(string))
				if m["inviter"] != b.userID("8:orgid:ana") || !strings.Contains(m["text"].(string), m["user"].(string)) {
					t.Errorf("%s: %v", how, m)
				}
			}
		}
		slices.Reverse(who)
		slices.Reverse(at)
		if want := []string{b.userID("8:orgid:bia"), b.userID("8:orgid:caio"), b.userID("8:orgid:duda")}; !slices.Equal(who, want) {
			t.Errorf("%s: %v, not %v", how, who, want)
		}
		if want := []string{"1700000004.999998", "1700000004.999999", "1700000005.000000"}; !slices.Equal(at, want) {
			t.Errorf("%s: at %v", how, at)
		}
	}
	if err := b.sync(ch, []rawMessage{people}); err != nil {
		t.Fatal(err)
	}
	check("as it happens")
	b.merge(ch, []rawMessage{people})
	check("read again")
}
