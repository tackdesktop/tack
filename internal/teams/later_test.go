package teams

import (
	"context"
	"encoding/json"
	"github.com/some-du6e/clack/internal/fakeslack"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSchedule(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	dm, _ := b.idOf(chatID)
	dest := `[{"channel_id":"` + dm + `"}]`
	blocks := `[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"até amanhã"}]}]}]`
	at := time.Now().Add(time.Hour)
	d, _ := call("drafts.create", "blocks", blocks, "destinations", dest)["draft"].(map[string]any)
	id := d["id"].(string)
	set := func(when string) map[string]any {
		return call("drafts.update", "draft_id", id, "blocks", blocks, "destinations", dest, "date_scheduled", when)
	}
	unix := strconv.FormatInt(at.Unix(), 10)
	if r := set(unix); r["ok"] == true {
		t.Fatal("scheduled though Teams refused: nobody would send it")
	}
	if b.Scheduled(id) {
		t.Error("remembered a refused one")
	}
	list := func(drafts string) { p.set("/v1/users/ME/drafts?", `{"drafts":[`+drafts+`]}`) }
	list("")
	p.set("POST /v1/users/ME/drafts", "null")
	if r := set(unix); r["ok"] != true || !b.Scheduled(id) {
		t.Fatalf("schedule: %v", r)
	}
	b.mu.Lock()
	client := b.booked[id].client
	b.mu.Unlock()
	mine := `{"id":"d1","clientmessageid":"` + client + `","draftType":"ScheduledDraft","innerThreadId":"` + chatID + `","content":"<p>até amanhã</p>","draftDetails":{"sendAt":"` + strconv.FormatInt(at.UnixMilli(), 10) + `"},"properties":{}}`
	other := `{"id":"d2","clientmessageid":"77","draftType":"ScheduledDraft","innerThreadId":"19:t@thread.tacv2;messageid=1700000004000","content":"<p>do celular</p>","draftDetails":{"sendAt":` + strconv.FormatInt(at.UnixMilli(), 10) + `},"properties":{}}`
	gone := strings.Replace(strings.Replace(other, "d2", "d3", 1), `"properties":{}`, `"properties":{"deletetime":1}`, 1)
	list(mine + "," + other + "," + strings.Replace(gone, `"77"`, `"78"`, 1))
	b.syncScheduled(context.Background())
	b.syncScheduled(context.Background())
	ds := b.sess.FS.KeptDrafts()
	if len(ds) != 2 || !strings.Contains(string(ds[0].Blocks)+string(ds[1].Blocks), "do celular") || !strings.Contains(string(ds[0].Destinations)+string(ds[1].Destinations), "1700000004.000000") {
		t.Fatalf("drafts: %+v", ds)
	}

	// changing it changes the one Teams has; taking it back leaves a draft
	if r := set(strconv.FormatInt(at.Add(time.Hour).Unix(), 10)); r["ok"] == true {
		t.Error("moved though Teams refused")
	}
	p.set("PUT /v1/users/ME/drafts/d1", "null")
	if r := set(strconv.FormatInt(at.Add(time.Hour).Unix(), 10)); r["ok"] != true {
		t.Errorf("move: %v", r)
	}
	p.set("DELETE /v1/users/ME/drafts/d1", "null")
	if r := set("0"); r["ok"] != true || b.Scheduled(id) || p.count("DELETE https://teams.cloud.microsoft/api/chatsvc/br/v1/users/ME/drafts/d1") != 1 {
		t.Errorf("take back: %v", r)
	}

	// sent: it leaves the list
	list("")
	b.syncScheduled(context.Background())
	if ds := b.sess.FS.KeptDrafts(); len(ds) != 1 || ds[0].DateScheduled != 0 {
		t.Errorf("after it went out: %+v", ds)
	}

	// what isn't sent yet is here the next time; what Teams keeps isn't twice
	raw, err := b.sess.World.State("me")
	if err != nil || !strings.Contains(string(raw), "até amanhã") || strings.Contains(string(raw), "do celular") {
		t.Errorf("state %s %v", raw, err)
	}
}

func TestSaved(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	dm, _ := b.idOf(chatID)
	call("conversations.history", "channel", dm)
	n := func() int { items, _ := call("saved.list")["saved_items"].([]any); return len(items) }
	add := func() map[string]any {
		return call("saved.add", "item_type", "message", "item_id", dm, "ts", "1700000002.000000")
	}
	if r := add(); r["ok"] == true || n() != 0 {
		t.Errorf("saved though Teams refused: %v", r)
	}
	p.set("PUT /rcmetadata/1700000002000", "null")
	if r := add(); r["ok"] != true || n() != 1 {
		t.Fatalf("save: %v", r)
	}
	entry := func(id, sub string) string { // one taken out stays in the list, marked
		return `{"id":"` + id + `9","properties":{"activity":"{\"activityType\":\"savedMessage\",\"activitySubtype\":\"` + sub + `\",\"sourceThreadId\":\"` + chatID + `\",\"sourceMessageId\":\"` + id + `\",\"activityTimestamp\":\"2026-01-02T03:04:05Z\"}"}}`
	}
	p.set("conversations/48:saved/messages", `{"messages":[`+entry("1700000001000", "saved")+","+entry("1700000002000", "unSaved")+`]}`)
	b.syncSaved(context.Background())
	items, _ := call("saved.list")["saved_items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["ts"] != "1700000001.000000" {
		t.Errorf("after another device changed it: %v", items)
	}
}

func TestOrgEmoji(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	b.remote.media = "https://br-prod.asyncgw.teams.microsoft.com"
	const key = "Navio Pronto;0-wcde-d3-5f5e4f"
	p.set("/customemoji/metadata", `{"categories":[{"emoticons":[{"id":"`+key+`"},{"id":"velho;0-a","isDeleted":true},{"id":"x;../evil"},{"id":"heart;0-b"}]}]}`)
	b.loadEmoji(context.Background())
	em, _ := call("emoji.list")["emoji"].(map[string]any)
	if len(em) != 2 || em["navio_pronto"] == nil || em["org_heart"] == nil {
		t.Fatalf("emoji: %v", em)
	}
	if n, ok := b.reactionName(key); !ok || n != "navio_pronto" {
		t.Errorf("reaction %q %v", n, ok)
	}
	if k, ok := b.reactionKey("navio_pronto"); !ok || k != key {
		t.Errorf("key %q", k)
	}
	_, blocks := toSlackWith(b.emojiHTML("navio_pronto"), nil, b.orgEmojiNamed)
	if !strings.Contains(string(blocks), `"name":"navio_pronto"`) {
		t.Errorf("there and back: %s", blocks)
	}
	if got := b.emojiHTML("heart"); strings.Contains(got, "<") {
		t.Errorf("a standard one: %q", got)
	}
}

func TestProfile(t *testing.T) {
	b, p, call := serveRemote(t)
	const oid, boss = "00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-000000000002"
	b.meet("8:orgid:"+oid, "Bia Nova")
	id := b.userID("8:orgid:" + oid)
	p.set("graph.microsoft.com/v1.0/users/"+oid+"?", `{"id":"`+oid+`","displayName":"Bia","department":"Dados","mail":"bia@contoso.example","businessPhones":["+55 11 5555"]}`)
	p.set("graph.microsoft.com/v1.0/users/"+oid+"/manager", `{"id":"`+boss+`","displayName":"Chefe"}`)
	raw, _ := json.Marshal(call("users.profile.getSections", "user", id))
	for _, want := range []string{"Dados", "bia@contoso.example", "+55 11 5555", b.userID("8:orgid:" + boss)} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("no %q in %s", want, raw)
		}
	}
	call("users.profile.getSections", "user", id)
	if n := p.count("graph.microsoft.com/v1.0/users/" + oid + "?"); n != 1 {
		t.Errorf("asked %d times", n)
	}
}

// What is scheduled, changed or taken back in Teams is so here when Teams says
// that it changed, in the same draft; and one made here isn't there twice while
// it is on its way.
func TestScheduledElsewhere(t *testing.T) {
	soon := plansSoon
	plansSoon = 20 * time.Millisecond
	t.Cleanup(func() { plansSoon = soon })
	b, p, call := serveRemoteAs(t, true)
	dm, _ := b.idOf(chatID)
	at := time.Now().Add(time.Hour).Truncate(time.Second)
	plan := func(client, text string, at time.Time) string {
		return `{"id":"d` + client + `","clientmessageid":"` + client + `","draftType":"ScheduledDraft","innerThreadId":"` + chatID + `","content":"<p>` + text + `</p>","draftDetails":{"sendAt":"` + strconv.FormatInt(at.UnixMilli(), 10) + `"},"properties":{}}`
	}
	var mu sync.Mutex
	there := "" // what Teams has
	set := func(s string) { mu.Lock(); there = s; mu.Unlock() }
	posted := make(chan string, 1)
	p.mu.Lock()
	p.hook = func(method, u, body string, _ bool) (int, string) {
		if !strings.Contains(u, "/v1/users/ME/drafts") {
			return 0, ""
		}
		switch method {
		case "GET":
			mu.Lock()
			defer mu.Unlock()
			return 200, `{"drafts":[` + there + `]}`
		case "POST":
			var w struct {
				Message struct {
					Client string `json:"clientmessageid"`
				} `json:"message"`
			}
			_ = json.Unmarshal([]byte(body), &w)
			posted <- w.Message.Client
			set(plan(w.Message.Client, "feita aqui", at))
			p.mu.Unlock() // Teams has it, and its answer takes a while: the list is read meanwhile
			time.Sleep(150 * time.Millisecond)
			p.mu.Lock()
			return 200, "null"
		}
		return 200, "null"
	}
	p.mu.Unlock()
	said := func(d fakeslack.Draft) string { return string(d.Blocks) }
	tell := func() { b.pushed(`{"channel":"event","eventKind":"drafts_changed","resourceType":"UpdateDraft"}`) }
	kept := b.sess.FS.KeptDrafts

	set(plan("77", "do celular", at))
	tell()
	eventually(t, "what was scheduled on the phone never came", func() bool { return len(kept()) == 1 && strings.Contains(said(kept()[0]), "do celular") })
	id := kept()[0].ID
	later := at.Add(30 * time.Minute)
	set(plan("77", "do celular", later))
	tell()
	eventually(t, "its new time never came", func() bool { return len(kept()) == 1 && kept()[0].DateScheduled == later.Unix() })
	set(plan("77", "outro texto", later))
	tell()
	eventually(t, "its new text never came", func() bool { return len(kept()) == 1 && strings.Contains(said(kept()[0]), "outro texto") })
	if kept()[0].ID != id || !b.Scheduled(id) {
		t.Error("it is another draft")
	}
	set("")
	tell()
	eventually(t, "taken back on the phone, it is still here", func() bool { return len(kept()) == 0 })

	// one made here: Teams says that something changed before it answers
	dest := `[{"channel_id":"` + dm + `"}]`
	blocks := `[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"feita aqui"}]}]}]`
	d, _ := call("drafts.create", "blocks", blocks, "destinations", dest)["draft"].(map[string]any)
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			case <-time.After(time.Millisecond):
				tell()
			}
		}
	}()
	if r := call("drafts.update", "draft_id", d["id"].(string), "blocks", blocks, "destinations", dest, "date_scheduled", strconv.FormatInt(at.Unix(), 10)); r["ok"] != true {
		t.Fatalf("schedule: %v", r)
	}
	<-posted
	time.Sleep(200 * time.Millisecond)
	close(stop)
	<-stopped
	if ds := kept(); len(ds) != 1 || ds[0].ID != d["id"] {
		t.Errorf("one scheduled here: %+v", ds)
	}
}
