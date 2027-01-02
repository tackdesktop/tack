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

// A message scheduled with a document and a picture on another device, or before Tack was
// opened again, keeps them when its time or its text is changed here, and when it is sent now.
func TestScheduledFilesElsewhere(t *testing.T) {
	soon := plansSoon
	plansSoon = 20 * time.Millisecond
	t.Cleanup(func() { plansSoon = soon })
	b, p, call := serveRemoteAs(t, true)
	at := time.Now().Add(time.Hour).Truncate(time.Second)
	const picture = "https://eu-api.asm.skype.com/v1/objects/0-eu-a/views/imgo"
	var mu sync.Mutex
	files, text, told := []string{"contrato.docx"}, "segue o contrato", ""
	plan := func() string {
		mu.Lock()
		defer mu.Unlock()
		var docs []obj
		for _, f := range files {
			docs = append(docs, obj{"fileName": f, "fileInfo": obj{"fileUrl": "https://contoso-my.sharepoint.com/personal/a/" + f}})
		}
		list, _ := json.Marshal(docs)
		raw, _ := json.Marshal(obj{"drafts": []any{obj{"id": "d77", "clientmessageid": "77", "draftType": "ScheduledDraft", "innerThreadId": chatID,
			"content":      `<p>` + text + `</p><p><img src="` + picture + `" itemtype="http://schema.skype.com/AMSImage"></p>`,
			"draftDetails": obj{"sendAt": strconv.FormatInt(at.UnixMilli(), 10)}, "properties": obj{"files": string(list)}}}})
		return string(raw)
	}
	p.mu.Lock()
	p.hook = func(method, u, body string, _ bool) (int, string) {
		switch {
		case strings.Contains(u, "/v1/users/ME/drafts") && method == "GET":
			return 200, plan()
		case strings.Contains(u, "/v1/users/ME/drafts") && method == "PUT", strings.HasSuffix(u, "/messages") && method == "POST":
			mu.Lock()
			told = body
			mu.Unlock()
			if method == "POST" {
				return 201, `{"OriginalArrivalTime":1700000009000}`
			}
			return 200, "null"
		}
		return 0, ""
	}
	p.mu.Unlock()
	tell := func() { b.pushed(`{"channel":"event","eventKind":"drafts_changed","resourceType":"UpdateDraft"}`) }
	kept := b.sess.FS.KeptDrafts
	tell()
	eventually(t, "it never came", func() bool { return len(kept()) == 1 })
	d := kept()[0]
	if len(d.FileIDs) != 2 {
		t.Fatalf("it has the files %v", d.FileIDs)
	}
	has := func(what string, want ...string) {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		for _, w := range want {
			if !strings.Contains(told, w) {
				t.Errorf("%s, Teams is told %s, without %s", what, told, w)
			}
		}
	}
	change := func(blocks string, ids []string, more time.Duration) map[string]any {
		raw, _ := json.Marshal(ids)
		return call("drafts.update", "draft_id", d.ID, "blocks", blocks, "destinations", string(d.Destinations), "file_ids", string(raw), "date_scheduled", strconv.FormatInt(at.Add(more).Unix(), 10))
	}
	if r := change(string(d.Blocks), d.FileIDs, time.Hour); r["ok"] != true {
		t.Fatal(r)
	}
	has("its time changed", "contrato.docx", picture, "segue o contrato")
	other := `[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"outro texto"}]}]}]`
	if r := change(other, d.FileIDs[:1], time.Hour); r["ok"] != true {
		t.Fatal(r)
	}
	has("its text changed and the document taken out", "outro texto", picture)
	if strings.Contains(told, "contrato.docx") {
		t.Errorf("the document is still there: %s", told)
	}

	seen := func() string {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.booked[d.ID].content
	}
	tell()
	eventually(t, "what was changed here was never seen there", func() bool { return seen() != "" })
	mu.Lock()
	files, text = []string{"contrato.docx", "anexo.docx"}, "agora com o anexo"
	mu.Unlock()
	tell()
	eventually(t, "what it gained on the phone never came", func() bool { return len(kept()) == 1 && len(kept()[0].FileIDs) == 3 })
	d = kept()[0]
	if r := change(string(d.Blocks), d.FileIDs, 2*time.Hour); r["ok"] != true {
		t.Fatal(r)
	}
	has("its time changed again", "contrato.docx", "anexo.docx", picture, "agora com o anexo")

	dm, _ := b.idOf(chatID)
	if r := call("files.share", "files", strings.Join(d.FileIDs, ","), "channel", dm, "blocks", string(d.Blocks)); r["ok"] != true {
		t.Fatal(r)
	}
	has("sent now", "contrato.docx", "anexo.docx", picture, "agora com o anexo")
}

// plannedThere is a bridge with one message that another device scheduled, and what Teams has
// of it: how many were made, and the last one sent or changed.
func plannedThere(t *testing.T, content string, files ...string) (b *Bridge, p *fakePage, call func(string, ...string) map[string]any, told func() string) {
	t.Helper()
	soon := plansSoon
	plansSoon = 20 * time.Millisecond
	t.Cleanup(func() { plansSoon = soon })
	b, p, call = serveRemoteAs(t, true)
	at := time.Now().Add(time.Hour).Truncate(time.Second)
	var docs []obj
	for _, f := range files {
		docs = append(docs, obj{"fileName": f, "fileInfo": obj{"fileUrl": "https://contoso-my.sharepoint.com/personal/a/" + f}})
	}
	list, _ := json.Marshal(docs)
	raw, _ := json.Marshal(obj{"drafts": []any{obj{"id": "d77", "clientmessageid": "77", "draftType": "ScheduledDraft", "innerThreadId": chatID, "content": content,
		"draftDetails": obj{"sendAt": strconv.FormatInt(at.UnixMilli(), 10)}, "properties": obj{"files": string(list)}}}})
	var mu sync.Mutex
	last, gone := "", false
	p.mu.Lock()
	p.hook = func(method, u, body string, _ bool) (int, string) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case strings.HasSuffix(u, "/messages") && method == "POST":
			last = body
			return 201, `{"OriginalArrivalTime":1700000009000}`
		case !strings.Contains(u, "/v1/users/ME/drafts"):
			return 0, ""
		case method == "GET" && gone:
			return 200, `{"drafts":[]}`
		case method == "GET":
			return 200, string(raw)
		case method == "DELETE":
			gone = true
		default:
			last = body
		}
		return 200, "null"
	}
	p.mu.Unlock()
	b.pushed(`{"channel":"event","eventKind":"drafts_changed","resourceType":"UpdateDraft"}`)
	eventually(t, "it never came", func() bool { return len(b.sess.FS.KeptDrafts()) == 1 })
	return b, p, call, func() string { mu.Lock(); defer mu.Unlock(); return last }
}

// A message scheduled on the phone, whose schedule is cancelled here: the draft has its files
// in the next run too, and they go with it.
func TestCancelledScheduleNextRun(t *testing.T) {
	const picture = "https://eu-api.asm.skype.com/v1/objects/0-eu-a/views/imgo"
	b, _, call, _ := plannedThere(t, `<p>segue o contrato</p><p><img src="`+picture+`" itemtype="http://schema.skype.com/AMSImage"></p>`, "contrato.docx")
	d := b.sess.FS.KeptDrafts()[0]
	ids, _ := json.Marshal(d.FileIDs)
	if r := call("drafts.update", "draft_id", d.ID, "blocks", string(d.Blocks), "destinations", string(d.Destinations), "file_ids", string(ids), "date_scheduled", "0"); r["ok"] != true {
		t.Fatal(r)
	}
	if b.sess.World.LooseFiles() {
		t.Error("its files aren't only of this run")
	}
	raw, err := b.sess.World.State("me")
	if err != nil {
		t.Fatal(err)
	}

	next, p, call := serveRemoteAs(t, true)
	if err := next.sess.World.Restore(raw); err != nil {
		t.Fatal(err)
	}
	ds := next.sess.FS.KeptDrafts()
	if len(ds) != 1 || len(ds[0].FileIDs) != 2 {
		t.Fatalf("the next run has %+v", ds)
	}
	for _, id := range ds[0].FileIDs {
		f, _ := call("files.info", "file", id)["file"].(map[string]any)
		if name, _ := f["name"].(string); name != "contrato.docx" && name != "imagem.png" && name != "image.png" {
			t.Errorf("a file is %v", f)
		} else if u, _ := f["thumb_360"].(string); strings.HasSuffix(name, ".png") && !strings.HasPrefix(u, next.base) {
			t.Errorf("the picture is at %q, and this run at %q", u, next.base)
		}
	}
	p.hook = func(method, u, _ string, _ bool) (int, string) {
		if strings.HasSuffix(u, "/messages") && method == "POST" {
			return 201, `{"OriginalArrivalTime":1700000009000}`
		}
		return 0, ""
	}
	ch := next.byConv[chatID]
	if r := call("files.share", "channel", ch, "files", strings.Join(ds[0].FileIDs, ","), "blocks", string(ds[0].Blocks), "client_msg_id", "11111111-2222-4333-8444-555555555555"); r["ok"] != true {
		t.Fatal(r)
	}
	if said := p.lastOf("POST", "/messages"); !strings.Contains(said, "contrato.docx") || !strings.Contains(said, picture) {
		t.Errorf("Teams is told %s", said)
	}
}

// While a scheduled message's file is on its way, another time for it waits and is a change of
// the same one, one that is deleted doesn't go out, and one that is only said again, as its
// field does, keeps its time.
func TestScheduleWhileItsFileGoes(t *testing.T) {
	for _, then := range []string{"another time", "deleted", "said again"} {
		t.Run(then, func(t *testing.T) {
			b, p, call := serveRemoteAs(t, true)
			gate := make(chan struct{})
			going := make(chan struct{}, 9)
			var mu sync.Mutex
			made := map[string]obj{} // what Teams has, by its id there
			count := map[string]int{}
			said := "" // the last change
			p.mu.Lock()
			p.hook = func(method, u, body string, _ bool) (int, string) {
				switch {
				case strings.HasSuffix(u, "/createUploadSession"):
					p.mu.Unlock()
					going <- struct{}{}
					<-gate
					p.mu.Lock()
					return 200, `{"uploadUrl":"https://contoso-my.sharepoint.com/up"}`
				case strings.HasSuffix(u, "/invite"):
					return 200, `{}`
				case !strings.Contains(u, "/v1/users/ME/drafts"):
					return 0, ""
				}
				mu.Lock()
				defer mu.Unlock()
				count[method]++
				switch method {
				case "GET":
					all := []any{}
					for _, d := range made {
						all = append(all, d)
					}
					raw, _ := json.Marshal(obj{"drafts": all})
					return 200, string(raw)
				case "POST":
					var d struct {
						Details obj `json:"draftDetails"`
						Message obj `json:"message"`
					}
					_ = json.Unmarshal([]byte(body), &d)
					made["d1"] = obj{"id": "d1", "clientmessageid": d.Message["clientmessageid"], "draftType": "ScheduledDraft", "innerThreadId": chatID,
						"content": d.Message["content"], "draftDetails": d.Details, "properties": obj{}}
				case "DELETE":
					delete(made, "d1")
				case "PUT":
					said = body
				}
				return 200, "null"
			}
			p.mu.Unlock()
			ch := b.byConv[chatID]
			x := uploaded(t, call, "x.pdf", "application/pdf", []byte("%PDF-1.4"))
			blocks := `[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"segue"}]}]}]`
			dest := `[{"channel_id":"` + ch + `","user_ids":[],"thread_ts":""}]`
			r := call("drafts.create", "blocks", blocks, "destinations", dest, "file_ids", `["`+x+`"]`, "client_msg_id", "c1", "is_from_composer", "true")
			draft, _ := r["draft"].(map[string]any)["id"].(string)
			at := func(h int) any {
				return call("drafts.update", "draft_id", draft, "blocks", blocks, "destinations", dest, "file_ids", `["`+x+`"]`, "date_scheduled", strconv.FormatInt(time.Now().Add(time.Duration(h)*time.Hour).Unix(), 10))["ok"]
			}
			first, second := make(chan any, 1), make(chan any, 1)
			go func() { first <- at(1) }()
			<-going
			go func() {
				switch then {
				case "deleted":
					second <- call("drafts.delete", "draft_id", draft)["ok"]
					return
				case "said again":
					second <- call("drafts.update", "draft_id", draft, "blocks", strings.Replace(blocks, "segue", "segue o contrato", 1), "destinations", dest, "file_ids", `["`+x+`"]`, "is_from_composer", "false")["ok"]
					return
				}
				second <- at(2)
			}()
			time.Sleep(100 * time.Millisecond)
			close(gate)
			if a, e := <-first, <-second; a != true || e != true {
				t.Errorf("the first is %v, the second %v", a, e)
			}
			mu.Lock()
			defer mu.Unlock()
			if count["POST"] != 1 || len(going) != 0 {
				t.Errorf("Teams was asked %v, and for the file %d times more", count, len(going))
			}
			if want := map[string]int{"another time": 1, "deleted": 0, "said again": 1}[then]; len(made) != want || want == 1 && count["PUT"] != 1 {
				t.Errorf("Teams has %d of it, asked %v", len(made), count)
			}
			if then == "said again" && (!strings.Contains(said, "segue o contrato") || b.sess.FS.KeptDrafts()[0].DateScheduled == 0) {
				t.Errorf("Teams was told %s, and here it is %+v", said, b.sess.FS.KeptDrafts()[0])
			}
		})
	}
}

// An answer with a quote that was scheduled on the phone still answers it once its time is
// changed here, twice.
func TestScheduledAnswerElsewhere(t *testing.T) {
	b, _, call, told := plannedThere(t, `<blockquote itemscope="" itemtype="http://schema.skype.com/Reply" itemid="1700000002000"><strong itemprop="mri" itemid="8:orgid:ana">Ana Modelo</strong><span itemprop="time" itemid="1700000002000"></span><p itemprop="preview">oi</p></blockquote><p>respondo amanhã</p>`)
	d := b.sess.FS.KeptDrafts()[0]
	for h := 2; h < 4; h++ {
		if r := call("drafts.update", "draft_id", d.ID, "blocks", string(d.Blocks), "destinations", string(d.Destinations), "file_ids", "[]", "date_scheduled", strconv.FormatInt(time.Now().Add(time.Duration(h)*time.Hour).Unix(), 10)); r["ok"] != true {
			t.Fatal(r)
		}
		var said struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		}
		_ = json.Unmarshal([]byte(told()), &said)
		if c := said.Message.Content; strings.Count(c, "<blockquote") != 1 || !strings.Contains(c, `itemtype="http://schema.skype.com/Reply" itemid="1700000002000"`) || !strings.Contains(c, "respondo amanhã") {
			t.Errorf("Teams is told %s", c)
		}
	}
}
