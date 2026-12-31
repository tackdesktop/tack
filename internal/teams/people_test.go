package teams

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/some-du6e/clack/internal/demo"
)

func TestNewChatIsBornWithItsFirstMessage(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	p.mu.Lock()
	p.answer["graph.microsoft.com/v1.0/users"] = `{"value":[{"id":"zoe","displayName":"Zoé Rascunho","mail":"zoe@contoso.example","jobTitle":"Dev"}]}`
	p.answer["POST /v1/threads"] = `{"id":"19:me_zoe@unq.gbl.spaces"}`
	p.answer["POST 19:me_zoe@unq.gbl.spaces/messages"] = `{"OriginalArrivalTime":1700000100000}`
	p.mu.Unlock()
	asked := func(part string) (n int) {
		p.mu.Lock()
		defer p.mu.Unlock()
		for _, a := range p.asked {
			if strings.Contains(a, part) {
				n++
			}
		}
		return n
	}
	b.FindPeople("zoé")
	b.FindPeople("zoé")
	if n := asked("v1.0/users"); n != 1 {
		t.Errorf("%d lookups", n)
	}
	zoe := b.userID("8:orgid:zoe")
	res := call("conversations.open", "users", zoe)
	c, _ := res["channel"].(map[string]any)
	ch, _ := c["id"].(string)
	if ch == "" || c["user"] != zoe {
		t.Fatalf("%v", res)
	}
	if asked("/v1/threads") != 0 {
		t.Error("an empty chat was created")
	}
	for range 2 {
		if r := call("chat.postMessage", "channel", ch, "text", "oi"); r["ok"] != true {
			t.Fatalf("%v", r)
		}
	}
	if n := asked("/v1/threads"); n != 1 {
		t.Errorf("created %d times", n)
	}
	// someone the viewer talks to already: the same chat
	if r := call("conversations.open", "users", b.userID("8:orgid:ana")); r["channel"].(map[string]any)["id"] != b.byConv[chatID] {
		t.Errorf("%v", r)
	}
}

// A group somebody was added to isn't the one of those who were in it before:
// a message meant for them would be read by who came.
func TestGroupThatGrewIsAnother(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	const conv = "19:g@thread.v2"
	ana, bia, carla, dan := "8:orgid:ana", "8:orgid:bia", "8:orgid:carla", "8:orgid:dan"
	b.umu.Lock()
	for _, m := range []string{ana, bia, carla, dan} {
		id := slackID("U", m)
		b.users[id] = User{MRI: m, Name: strings.TrimPrefix(m, "8:orgid:")}
	}
	b.umu.Unlock()
	c := b.conversation(Chat{ID: conv, Members: []string{b.tenant.Self, ana, bia}, Open: true})
	b.sess.World.AddConv(c, "")
	p.set("PUT threads/"+conv+"/members", "null")
	p.set("DELETE threads/"+conv+"/members/8:orgid:", "null")
	in := func(who ...string) {
		var ms []string
		for _, m := range append(who, b.tenant.Self, "28:bot") {
			ms = append(ms, `{"id":"`+m+`"}`)
		}
		p.set("threads/"+conv+"/members?", `{"members":[`+strings.Join(ms, ",")+`]}`)
	}
	open := func(who ...string) string {
		t.Helper()
		var ids []string
		for _, m := range who {
			ids = append(ids, b.userID(m))
		}
		ch, _ := call("conversations.open", "users", strings.Join(ids, ","))["channel"].(map[string]any)
		id, _ := ch["id"].(string)
		return id
	}
	in(ana, bia)
	if got := open(ana, bia); got != c.ID {
		t.Fatalf("their group is %s, not %s", c.ID, got)
	}
	// added here
	if r := call("conversations.invite", "channel", c.ID, "users", b.userID(carla)); r["ok"] != true {
		t.Fatalf("%v", r)
	}
	p.set("threads/"+conv+"/members?", `{"members":[]}`) // Teams doesn't say who is in it: what was done here is known
	if got := open(ana, bia); got == c.ID || got == "" {
		t.Errorf("a message for two goes to the group of three: %q", got)
	}
	in(ana, bia, carla)
	if got := open(ana, bia); got == c.ID || got == "" {
		t.Errorf("a message for two goes to the group of three: %q", got)
	}
	if got := open(ana, bia, carla); got != c.ID {
		t.Errorf("the three have a group: %q", got)
	}
	// taken out here
	if r := call("conversations.kick", "channel", c.ID, "user", b.userID(carla)); r["ok"] != true {
		t.Fatalf("%v", r)
	}
	in(ana, bia)
	if got := open(ana, bia, carla); got == c.ID {
		t.Error("who left is still in it")
	}
	// added by somebody else, and nobody said it here
	b.regroup(c.ID, []string{b.userID(carla)}, "")
	in(ana, bia, carla, dan)
	if got := open(ana, bia, carla); got == c.ID {
		t.Error("a message for three goes to the group of four")
	}
}

// People added to a chat before its first message are in the one Teams makes.
func TestAddedBeforeTheFirstMessage(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	ana, bia, carla := "8:orgid:ana", "8:orgid:bia", "8:orgid:carla"
	b.umu.Lock()
	for _, m := range []string{ana, bia, carla} {
		b.users[slackID("U", m)] = User{MRI: m, Name: strings.TrimPrefix(m, "8:orgid:")}
	}
	b.umu.Unlock()
	p.set("POST /v1/threads", `{"id":"19:novo@thread.v2"}`)
	p.set("POST 19:novo@thread.v2/messages", `{"OriginalArrivalTime":1700000100000}`)
	c, _ := call("conversations.open", "users", b.userID(ana)+","+b.userID(bia))["channel"].(map[string]any)
	ch, _ := c["id"].(string)
	if !strings.HasPrefix(ch, "G") {
		t.Fatalf("%v", c)
	}
	if r := call("conversations.invite", "channel", ch, "users", b.userID(carla)); r["ok"] != true {
		t.Fatalf("before the first message: %v", r)
	}
	if r := call("conversations.kick", "channel", ch, "user", b.userID(bia)); r["ok"] != true {
		t.Fatalf("%v", r)
	}
	if r := call("chat.postMessage", "channel", ch, "text", "oi"); r["ok"] != true {
		t.Fatalf("%v", r)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, a := range p.asked {
		if strings.HasPrefix(a, "POST ") && strings.HasSuffix(a, "/v1/threads") {
			if s := p.sent[i]; !strings.Contains(s, ana) || !strings.Contains(s, carla) || strings.Contains(s, bia) {
				t.Errorf("made with %s", s)
			}
			return
		}
	}
	t.Error("the chat wasn't made")
}

// Two left of a new group are still a group: their own chat is another. Who went
// while Teams was making it doesn't stay in it.
func TestLeftBeforeTheFirstMessage(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	ana, bia, carla := "8:orgid:ana", "8:orgid:bia", "8:orgid:carla"
	b.umu.Lock()
	for _, m := range []string{ana, bia, carla} {
		b.users[slackID("U", m)] = User{MRI: m, Name: strings.TrimPrefix(m, "8:orgid:")}
	}
	b.umu.Unlock()
	open := func(who ...string) string {
		t.Helper()
		var ids []string
		for _, m := range who {
			ids = append(ids, b.userID(m))
		}
		c, _ := call("conversations.open", "users", strings.Join(ids, ","))["channel"].(map[string]any)
		id, _ := c["id"].(string)
		return id
	}
	dm := open(ana)
	ch := open(ana, bia)
	if again := open(ana, bia); again != ch || dm == "" || dm == ch {
		t.Fatalf("%q, %q, %q", dm, ch, again)
	}
	if err := b.Kick(ch, b.userID(bia)); err != nil {
		t.Fatal(err)
	}
	var made []string
	p.mu.Lock()
	p.hook = func(method, u, body string, _ bool) (int, string) {
		if method == "POST" && strings.HasSuffix(u, "/v1/threads") {
			made = append(made, body)
			if len(made) == 2 { // somebody goes meanwhile
				b.mu.Lock()
				for id := range b.unborn {
					if id != dm {
						b.unborn[id] = slices.DeleteFunc(slices.Clone(b.unborn[id]), func(m string) bool { return m == carla })
					}
				}
				b.mu.Unlock()
			}
			return 201, `{"threadId":"19:novo` + strconv.Itoa(len(made)) + `@thread.v2"}`
		}
		return 0, ""
	}
	p.mu.Unlock()
	if id, err := b.born(context.Background(), ch, "x"); err != nil || id != "19:novo1@thread.v2" || !strings.Contains(made[0], `"fixedRoster":false`) || strings.Contains(made[0], bia) {
		t.Errorf("%q %v %q", id, err, made)
	}
	if conv, _ := b.convOf(dm); strings.HasPrefix(conv, "19:novo") {
		t.Errorf("the chat of two is %s", conv)
	}
	p.set("DELETE threads/19:novo2@thread.v2/members/"+carla, "null")
	ch = open(ana, bia, carla)
	if id, err := b.born(context.Background(), ch, "x"); err != nil || id != "19:novo2@thread.v2" {
		t.Errorf("%q %v", id, err)
	}
	if n := p.count("19:novo2@thread.v2/members/" + carla); n != 1 {
		t.Errorf("who went while it was being made was taken out %d times", n)
	}
}

// A group with a bot is still found by its people, and one the viewer left isn't.
func TestGroupWithABotAndOneLeft(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	const conv = "19:g@thread.v2"
	ana, bia, bot := "8:orgid:ana", "8:orgid:bia", "28:robo"
	b.umu.Lock()
	for _, m := range []string{ana, bia, bot} {
		b.users[slackID("U", m)] = User{MRI: m, Name: m[strings.LastIndex(m, ":")+1:]}
	}
	b.umu.Unlock()
	c := b.conversation(Chat{ID: conv, Members: []string{b.tenant.Self, ana, bot}, Topic: "Obra", Open: true})
	b.sess.World.AddConv(c, "")
	roster := "threads/" + conv + "/members?"
	p.set(roster, `{"members":[{"id":"`+b.tenant.Self+`"},{"id":"`+ana+`"}]}`)
	want := []string{b.userID(ana), b.userID(bot)}
	for range 2 {
		if got, ok := b.Start(want); !ok || got != c.ID {
			t.Fatalf("the group with a bot: %q, %v", got, ok)
		}
	}

	two := b.conversation(Chat{ID: "19:h@thread.v2", Members: []string{b.tenant.Self, ana, bia}, Topic: "Outra", Open: true})
	b.sess.World.AddConv(two, "")
	if got, _ := b.Start([]string{b.userID(ana), b.userID(bia)}); got == two.ID { // the page answers 404: they are out of it
		t.Error("a group they aren't in anymore")
	}
	p.set("DELETE threads/"+conv+"/members/8:orgid:", "null")
	if r := call("conversations.leave", "channel", c.ID); r["ok"] != true {
		t.Fatalf("%v", r)
	}
	p.set(roster, `{"members":[]}`)
	if got, _ := b.Start(want); got == c.ID {
		t.Error("the group they left")
	}
}

// Somebody else adds a person to a group: it is told as a message, and from then
// on they are one of the group's.
func TestSomebodyElseAddsToAGroup(t *testing.T) {
	b, p, _ := serveRemoteAs(t, true)
	const conv = "19:g@thread.v2"
	c := b.conversation(Chat{ID: conv, Members: []string{b.tenant.Self, "8:orgid:ana"}, Topic: "Obra", Open: true})
	b.sess.World.AddConv(c, "")
	p.set("threads/"+conv+"/members?", `{"members":[{"id":"`+b.tenant.Self+`"},{"id":"8:orgid:ana"},{"id":"8:orgid:bia"}]}`)
	count := func() int {
		b.umu.RLock()
		defer b.umu.RUnlock()
		return len(b.members[c.ID])
	}
	if err := b.sync(c.ID, []rawMessage{{ID: "1700000005000", MessageType: "ThreadActivity/AddMember", Content: "<addmember><target>8:orgid:bia</target></addmember>"}}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "who was added isn't one of them", func() bool { return count() == 3 })
}

func TestDocument(t *testing.T) {
	d := document{Name: "Plano Q3.DOCX", URL: "https://contoso-my.sharepoint.com/personal/ann_contoso_com/Documents/Plano.DOCX", UID: "u"}
	p := d.property()
	if p["baseUrl"] != "https://contoso-my.sharepoint.com/personal/ann_contoso_com/" || p["fileType"] != "docx" {
		t.Errorf("%v", p)
	}
	for in, want := range map[string]string{` a/b:c?.txt. `: "a_b_c_.txt", "50% #1.pdf": "50_ _1.pdf"} {
		if got := safeFileName(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	if safeFileName("...") == "" {
		t.Error("empty name")
	}
}

func TestAllowedGraph(t *testing.T) {
	up := graph + "/me/drive/root:/Microsoft%20Teams%20Chat%20Files/a.pdf:/createUploadSession"
	for _, c := range []struct {
		method, url string
		write, want bool
	}{
		{"GET", graph + "/users?$top=5", false, true},
		{"GET", graph + "/me/messages", true, false},
		{"POST", up, false, false},
		{"POST", up, true, true},
		{"POST", graph + "/drives/d/items/i/invite", true, true},
		{"POST", graph + "/me/sendMail", true, false},
		{"DELETE", graph + "/drives/d/items/i", true, false},
		{"POST", "https://graph.microsoft.com.evil.example/v1.0/drives/d/items/i/invite", true, false},
		{"GET", graph + "/users/../me/messages", true, false},
	} {
		if got := allowedGraph(c.method, c.url, c.write); got != c.want {
			t.Errorf("%s %s write=%v: %v", c.method, c.url, c.write, got)
		}
	}
	for u, want := range map[string]bool{"https://contoso-my.sharepoint.com/x": true, "https://evil.example/x": false, "http://contoso.sharepoint.com/x": false} {
		if uploadHost(u) != want {
			t.Error(u)
		}
	}
	_ = demo.SelfID
}
