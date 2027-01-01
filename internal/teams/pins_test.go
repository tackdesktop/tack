package teams

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

const (
	oldPin    = "1690000000000" // pinned, and further back than the page
	markedPin = "1700000001000" // says it is pinned, and isn't any more
	plainMsg  = "1700000002000"
)

func pinbarOf(root string, inFolder ...string) string {
	item := func(id string) string {
		return `{"type":"pinmsg","pinBarItemId":"` + id + `","pinnedMessageProperties":{"messageId":"` + id + `","rootMessageId":"` + id + `","pinnedDateTime":"` + id + `"}}`
	}
	var kids []string
	for _, id := range inFolder {
		kids = append(kids, item(id))
	}
	all := []string{`{"type":"folder","pinBarItemId":"pasta","children":[` + strings.Join(kids, ",") + `]}`, `{"type":"tab","pinBarItemId":"aba"}`}
	if root != "" {
		all = append(all, item(root))
	}
	return `{"pinBarId":"x","children":[` + strings.Join(all, ",") + `]}`
}

func pinTexts(m map[string]any) string {
	var out []string
	for _, x := range m["items"].([]any) {
		msg := x.(map[string]any)["message"].(map[string]any)
		out = append(out, fmt.Sprint(msg["text"], "/", x.(map[string]any)["created_by"]))
	}
	return strings.Join(out, "|")
}

func pinnedHere(m map[string]any) (out []string) {
	for _, x := range m["messages"].([]any) {
		if x.(map[string]any)["pinned_info"] != nil {
			out = append(out, x.(map[string]any)["text"].(string))
		}
	}
	return out
}

func soon(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if f() {
			return
		}
	}
	t.Fatal("not in time: ", what)
}

func TestChatPins(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	dm := b.byConv[chatID]
	p.set("/chats/"+chatID+"/pinbar", pinbarOf("", oldPin))
	p.set("conversations/"+chatID+"/messages/"+oldPin, `{"id":"`+oldPin+`","messagetype":"Text","content":"antiga","from":"8:orgid:ana"}`)
	key := "conversations/" + chatID + "/messages"
	p.set("POST /pinbar", `{}`)
	p.set("DELETE /pinbar", `{}`)
	p.set(key, strings.Replace(p.answer[key], `"properties":{"files"`, `"properties":{"pinned":"{\"creatorId\":\"\",\"pinnedTime\":1700000001500}","files"`, 1))

	// the list says what is pinned, not the mark a message kept
	hist := func() map[string]any { return call("conversations.history", "channel", dm) }
	if got := pinnedHere(hist()); len(got) != 0 {
		t.Errorf("shown as pinned: %v", got)
	}
	if got := pinTexts(call("pins.list", "channel", dm)); got != "antiga/" {
		t.Errorf("pins: %q", got)
	}

	// one more, from the viewer; it stays when the message comes again
	ts, _ := slackTS(plainMsg)
	if r := call("pins.add", "channel", dm, "timestamp", ts); r["ok"] != true {
		t.Fatal(r)
	}
	var body map[string]any
	_ = json.Unmarshal([]byte(p.lastOf("POST", "/pinbar")), &body)
	if body["pinbarOperation"] != "add" || body["pinbarItemId"] != plainMsg || body["pinbarParentItemId"] != "" {
		t.Errorf("sent %v", body)
	}
	one := rawMessage{ID: plainMsg, MessageType: "RichText/Html", Content: "<p>oi, editada</p>", From: "8:orgid:ana"}
	if err := b.sync(dm, []rawMessage{one}); err != nil {
		t.Fatal(err)
	}
	if got := pinnedHere(hist()); len(got) != 1 || got[0] != "oi, editada" {
		t.Errorf("after it came again: %v", got)
	}

	// someone else takes it out and pins another: the notice says who
	p.set("/chats/"+chatID+"/pinbar", pinbarOf(markedPin, oldPin))
	b.sync(dm, []rawMessage{{ID: "1700000009000", MessageType: pinsNotice, Content: `{"eventtime":1700000009000,"operation":"xxxxxx","userId":"8:orgid:ana"}`}})
	want := "a &lt; b/" + b.userID("8:orgid:ana") + "|antiga/"
	soon(t, "the new list", func() bool { return pinTexts(call("pins.list", "channel", dm)) == want })
	if got := pinnedHere(hist()); len(got) != 1 || got[0] != "a &lt; b" {
		t.Errorf("after the notice: %v", got)
	}

	// taking out one that is in the folder names the folder, and works
	// though the message isn't loaded
	old, _ := slackTS(oldPin)
	if r := call("pins.remove", "channel", dm, "timestamp", old); r["ok"] != true {
		t.Fatal(r)
	}
	body = nil
	_ = json.Unmarshal([]byte(p.lastOf("DELETE", "/pinbar")), &body)
	if body["pinbarOperation"] != "remove" || body["pinbarParentItemId"] != "pasta" {
		t.Errorf("sent %v", body)
	}
	if got := pinTexts(call("pins.list", "channel", dm)); strings.Contains(got, "antiga") {
		t.Errorf("still there: %q", got)
	}
}

func TestChannelPins(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	const conv = "19:t@thread.tacv2"
	ch := b.byConv[conv]
	p.set("/channels/"+conv+"/pins", `{"messages":[{"id":"`+oldPin+`","messagetype":"Text","content":"aviso","from":"8:orgid:ana","conversationLink":"https://x/conversations/`+conv+`;messageid=`+oldPin+`",
		"properties":{"pinned":"{\"creatorId\":\"8:orgid:ana\",\"pinnedTime\":\"1690000001000\"}"}}]}`)
	if got := pinTexts(call("pins.list", "channel", ch)); got != "aviso/"+b.userID("8:orgid:ana") {
		t.Errorf("pins: %q", got)
	}
	call("conversations.history", "channel", ch)
	root, _ := slackTS("1700000004000")
	p.set("POST /posts/1700000004000/pin", `{}`)
	p.set("DELETE /posts/1700000004000/pin", `{}`)
	for _, method := range []string{"pins.add", "pins.remove"} {
		if r := call(method, "channel", ch, "timestamp", root); r["ok"] != true {
			t.Errorf("%s: %v", method, r)
		}
		verb := map[string]string{"pins.add": "POST ", "pins.remove": "DELETE "}[method]
		if at := p.asked[len(p.asked)-1]; !strings.HasPrefix(at, verb) || !strings.HasSuffix(at, "/api/v1/teams/"+conv+"/channels/"+conv+"/posts/1700000004000/pin") {
			t.Errorf("asked %s", at)
		}
	}
	// Teams pins posts only
	reply, _ := slackTS("1700000005000")
	if r := call("pins.add", "channel", ch, "timestamp", reply); r["error"] != "restricted_action" {
		t.Errorf("a reply: %v", r)
	}
}

func TestAllowedPins(t *testing.T) {
	const at = "https://teams.microsoft.com/api/csa/amer/api/v1/"
	r := &Remote{write: true}
	for u, want := range map[string]bool{
		"chats/19%3Ax%40unq.gbl.spaces/pinbar":                        true,
		"chats/48%3Anotes/pinbar":                                     false,
		"chats/19%3Ax%40unq.gbl.spaces/pinbar?a=1":                    false,
		"teams/19%3At/channels/19%3Ac/posts/17/pin":                   true,
		"teams/19%3At/channels/19%3Ac/posts/17":                       false,
		"teams/19%3At/channels/19%3Ac/posts/x/pin":                    false,
		"teams/19%3At/channels/19%3Ac%2Fposts%2F1%2Fpin/posts/17/pin": false,
		"teams/19%3At/channels/19%3Ac":                                false,
	} {
		if got := r.allowedWrite("DELETE", at+u); got != want {
			t.Errorf("DELETE %s: %v", u, got)
		}
	}
	if r.allowedWrite("PUT", at+"teams/19%3At/channels/19%3Ac/posts/17/pin") {
		t.Error("PUT")
	}
	only := &Remote{write: true, only: "19:other"}
	if only.allowedWrite("POST", at+"teams/19%3At/channels/19%3Ac/posts/17/pin") {
		t.Error("another conversation's")
	}
}
