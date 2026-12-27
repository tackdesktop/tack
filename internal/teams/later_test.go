package teams

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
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
