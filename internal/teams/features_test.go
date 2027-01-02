package teams

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/some-du6e/clack/internal/emoji"
)

func TestAllowedWrite(t *testing.T) {
	const c = "https://teams.cloud.microsoft/api/chatsvc/br/v1/users/ME/conversations/"
	const conv = "19:a_b@unq.gbl.spaces"
	r := &Remote{write: true}
	for _, x := range []struct {
		method, url string
		want        bool
	}{
		{"POST", c + conv + "/messages", true},
		{"POST", c + "19%3Aa_b%40unq.gbl.spaces/messages", true},
		{"POST", c + "19:x@thread.tacv2%3Bmessageid=17/messages", true},
		{"PUT", c + conv + "/messages/17", true},
		{"DELETE", c + conv + "/messages/17?behavior=softDelete", true},
		{"PUT", c + conv + "/messages/17/properties?name=emotions", true},
		{"PUT", c + conv + "/properties?name=consumptionhorizon", true},
		{"DELETE", c + conv + "/messages/17", false},
		{"DELETE", c + conv, false},
		{"PUT", c + conv + "/properties?name=picture", false},
		{"POST", c + "48:notes/messages", true},
		{"POST", c + "48:notifications/messages", false},
		{"POST", c + conv + "/members", false},
		{"POST", c + "19:a%2Fb/messages", false},
		{"POST", "https://evil.example/api/chatsvc/br/v1/users/ME/conversations/" + conv + "/messages", false},
	} {
		if got := r.allowedWrite(x.method, x.url); got != x.want {
			t.Errorf("%s %s: %v, want %v", x.method, x.url, got, x.want)
		}
	}
	r.only = "19:other@thread.v2"
	if r.allowedWrite("POST", c+conv+"/messages") {
		t.Error("only didn't limit the conversation")
	}
}

func TestAllowedForward(t *testing.T) {
	const c = "https://teams.cloud.microsoft/api/chatsvc/br/v1/users/ME/conversations/"
	r, one := &Remote{write: true}, &Remote{write: true, only: "19:a_b@unq.gbl.spaces"}
	for u, want := range map[string]bool{
		c + "19:a_b@unq.gbl.spaces/messages/forward":                true,
		c + "48:notes/messages/forward":                             true,
		c + "19:a_b@unq.gbl.spaces/messages/forward?x=1":            false,
		c + "19:t@thread.tacv2%3Bmessageid=1/messages/forward":      false,
		c + "48:notifications/messages/forward":                     false,
		c + "19:a_b@unq.gbl.spaces/messages/forward/1":              false,
		"https://contoso.example/v1/users/ME/conversations/forward": false,
	} {
		if got := r.allowedWrite("POST", u); got != want {
			t.Errorf("%s: %v", u, got)
		}
		if r.allowedWrite("PUT", u) || one.allowedWrite("POST", u) {
			t.Errorf("%s: put, or while writing in one conversation only", u)
		}
	}
}

func TestAllowedMedia(t *testing.T) {
	for u, want := range map[string]bool{
		"https://eu-api.asm.skype.com/v1/objects/0-weu-d1-abc/views/imgo":                                   true,
		"https://eu-prod.asyncgw.teams.microsoft.com/v1/objects/0-weu-d1-abc/views/imgpsh_fullsize":         true,
		"https://graph.microsoft.com/v1.0/users/00000000-0000-0000-0000-000000000000/photos/240x240/$value": true,
		"https://graph.microsoft.com/v1.0/me/messages":                                                      false,
		"https://asm.skype.com.evil.example/v1/objects/a/views/imgo":                                        false,
		"http://eu-api.asm.skype.com/v1/objects/a/views/imgo":                                               false,
		"https://eu-api.asm.skype.com/v1/objects/a/content/imgpsh":                                          false,
	} {
		if got := allowedMedia(u); got != want {
			t.Errorf("%s: %v", u, got)
		}
	}
}

func lastAsked(p *fakePage) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.asked[len(p.asked)-1]
}

func TestWrites(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	dm, ch := b.byConv[chatID], b.byConv["19:t@thread.tacv2"]
	call("conversations.history", "channel", dm)
	call("conversations.history", "channel", ch)
	p.mu.Lock()
	p.answer["POST conversations/"+chatID+"/messages"] = `{"OriginalArrivalTime":1700000020000}`
	p.answer["POST conversations/19:t@thread.tacv2;messageid=1700000004000/messages"] = `{"OriginalArrivalTime":1700000021000}`
	for _, m := range []string{"PUT", "DELETE"} {
		p.answer[m+" conversations/"+chatID+"/messages/1700000020000"] = `null`
		p.answer[m+" conversations/"+chatID+"/messages/1700000002000/properties?name=emotions"] = `null`
	}
	p.mu.Unlock()

	r := call("chat.postMessage", "channel", dm, "text", "teste")
	if r["ok"] != true || r["ts"] != "1700000020.000000" {
		t.Fatalf("send: %v", r)
	}
	if got := texts(call("conversations.history", "channel", dm)); got[0] != "teste" {
		t.Errorf("after sending: %q", got)
	}
	if r := call("chat.postMessage", "channel", ch, "text", "resposta minha", "thread_ts", "1700000004.000000"); r["ok"] != true {
		t.Errorf("thread reply: %v", r)
	}
	if got := texts(call("conversations.replies", "channel", ch, "ts", "1700000004.000000")); got[len(got)-1] != "resposta minha" {
		t.Errorf("thread: %q", got)
	}
	p.set("conversations/"+chatID+"/messages/1700000020000?", `{"id":"1700000020000","messagetype":"RichText/Html","content":"<p>teste</p>","properties":{}}`)
	if r := call("chat.update", "channel", dm, "ts", "1700000020.000000", "text", "teste editado"); r["ok"] != true {
		t.Errorf("edit: %v", r)
	}
	if r := call("reactions.add", "channel", dm, "timestamp", "1700000002.000000", "name", "tada"); r["ok"] != true {
		t.Errorf("react: %v", r)
	}
	if r := call("chat.delete", "channel", dm, "ts", "1700000020.000000"); r["ok"] != true {
		t.Errorf("delete: %v", r)
	}
	if a := lastAsked(p); a != "DELETE https://teams.cloud.microsoft/api/chatsvc/br/v1/users/ME/conversations/"+chatID+"/messages/1700000020000?behavior=softDelete" {
		t.Errorf("last request: %s", a)
	}
	// what can't be read first isn't edited: its parts would be lost
	if r := call("chat.update", "channel", dm, "ts", "1700000001.000000", "text", "x"); r["ok"] != false {
		t.Error("edited a message without reading it")
	}
	// Teams refuses: nothing is stored
	n := len(texts(call("conversations.history", "channel", dm)))
	p.mu.Lock()
	delete(p.answer, "POST conversations/"+chatID+"/messages")
	p.mu.Unlock()
	if r := call("chat.postMessage", "channel", dm, "text", "perdida"); r["ok"] != false {
		t.Errorf("a refused message was accepted: %v", r)
	}
	if m := len(texts(call("conversations.history", "channel", dm))); m != n {
		t.Error("a refused message was stored")
	}
	// what has no Teams side is refused, not faked
	for _, m := range []string{"pins.add", "conversations.leave", "files.getUploadURLExternal"} {
		if r := call(m, "channel", dm, "timestamp", "1700000002.000000"); r["error"] != "restricted_action" {
			t.Errorf("%s: %v", m, r)
		}
	}
}

// Teams marks every 1:1 chat hidden; they must be here all the same, and
// the viewer's own sections before the DMs. The calendar is over them all.
func TestSidebar(t *testing.T) {
	b, _, call := serveRemote(t)
	dms := call("sidebar.dms")
	if ims := dms["ims"].([]any); len(ims) != 4 || ims[0].(map[string]any)["is_open"] != true {
		t.Errorf("DMs: %v", dms)
	}
	var got []string
	for _, s := range call("users.channelSections.list")["channel_sections"].([]any) {
		m := s.(map[string]any)
		n := m["type"].(string)
		if n == "standard" {
			n = m["name"].(string)
		}
		got = append(got, n)
	}
	if want := []string{"recent_apps", "Minha seção", "temporary_channels", "direct_messages", "Time", "Reuniões", "channels"}; !slices.Equal(got, want) {
		t.Errorf("sections %q, want %q", got, want)
	}
	if len(b.tenant.Folders) != 1 {
		t.Errorf("folders %+v", b.tenant.Folders)
	}
}

func TestCards(t *testing.T) {
	raw := func(cards string) rawMessage {
		var m rawMessage
		b, _ := json.Marshal(map[string]any{"id": "1700000000000", "from": "28:bot", "messagetype": "RichText/Html", "content": "", "properties": map[string]any{"cards": cards}})
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	m, _, ok := raw(`[{"contentType":"application/vnd.microsoft.teams.card.o365connector","content":{"themeColor":"#E01E5A","title":"Alarme: **API fora**",
		"sections":[{"activityTitle":"Produção","facts":[{"name":"Serviço:","value":"busca"}],"potentialAction":[{"name":"Abrir","targets":[{"os":"default","uri":"https://contoso.example/a"}]}]}]}}]`).message()
	if !ok || len(m.Attachments) != 1 {
		t.Fatalf("connector: %+v", m)
	}
	a := m.Attachments[0]
	if a.Color != "E01E5A" || a.Title != "Alarme: *API fora*" || a.Text != "Produção\n<https://contoso.example/a|Abrir>" || a.Fields[0].Title != "Serviço" {
		t.Errorf("connector: %+v", a)
	}
	m, _, _ = raw(`[{"contentType":"application/vnd.microsoft.card.adaptive","content":"{\"type\":\"AdaptiveCard\",\"body\":[{\"type\":\"Container\",\"style\":\"attention\",\"items\":[{\"type\":\"TextBlock\",\"text\":\"Falhou\",\"weight\":\"Bolder\"},{\"type\":\"TextBlock\",\"text\":\"Veja [o log](https://contoso.example/l)\"},{\"type\":\"FactSet\",\"facts\":[{\"title\":\"Ramo\",\"value\":\"main\"}]}]}],\"actions\":[{\"type\":\"Action.OpenUrl\",\"title\":\"Ver\",\"url\":\"https://contoso.example/v\"}]}"}]`).message()
	a = m.Attachments[0]
	if a.Color != "e01e5a" || a.Title != "Falhou" || a.Text != "Veja <https://contoso.example/l|o log>\n<https://contoso.example/v|Ver>" || a.Fields[0].Value != "main" {
		t.Errorf("adaptive: %+v", a)
	}
}

// A card as an alarm's app writes it: Markdown in one text, and buttons that
// only the app can answer.
func TestCardMarkdown(t *testing.T) {
	card, _ := json.Marshal(map[string]any{"type": "AdaptiveCard", "body": []any{
		map[string]any{"type": "TextBlock", "text": "#### 🚨 Alerta AL-12 criado:\n           \n**\\[TESTE\\] pode ignorar**, *hoje*:\n     \nUm texto \\*assim\\*.\n- um\n- dois\n\n🔴 **Estado**: Aberto \n\n"},
		map[string]any{"type": "TextBlock", "text": "SEV1", "isSubtle": true}, map[string]any{"type": "TextBlock", "text": "escondido", "isVisible": false}},
		"actions": []any{map[string]any{"type": "Action.Submit", "title": "👀 Assumir"}, map[string]any{"type": "Action.OpenUrl", "title": "🔗 Ver", "url": "https://contoso.example/a"}}})
	list, _ := json.Marshal([]any{map[string]any{"contentType": "application/vnd.microsoft.card.adaptive", "content": string(card)}})
	prop, _ := json.Marshal(string(list))
	as := cards(rawMessage{Properties: map[string]json.RawMessage{"cards": prop}})
	if len(as) != 1 {
		t.Fatalf("%d cards", len(as))
	}
	var blocks []map[string]any
	if err := json.Unmarshal(as[0].Blocks, &blocks); err != nil || len(blocks) != 4 {
		t.Fatalf("%v: %s", err, as[0].Blocks)
	}
	text := blocks[0]["text"].(map[string]any)["text"]
	if want := "*🚨 Alerta AL-12 criado:*\n*[TESTE] pode ignorar*, _hoje_:\nUm texto *assim*.\n• um\n• dois\n🔴 *Estado*: Aberto"; text != want {
		t.Errorf("text\n%s\nwant\n%s", text, want)
	}
	all := string(as[0].Blocks)
	for _, want := range []string{"Responder no Teams", "👀 Assumir", ":link: Ver", `"url":"https://contoso.example/a"`, `"type":"context"`} {
		if !strings.Contains(all, want) {
			t.Errorf("no %s in %s", want, all)
		}
	}
	if strings.Contains(all, "escondido") {
		t.Error("a hidden part shows")
	}
}

func TestEmotionTable(t *testing.T) {
	b := New(Tenant{Self: "8:orgid:me"}, nil)
	for key, want := range map[string]string{"like": "+1", "1f601_beamingfacewithsmilingeyes": "grin", "rofl": "rolling_on_the_floor_laughing", "yes-tone2": "+1::skin-tone-3"} {
		if got, ok := b.reactionName(key); !ok || got != want {
			t.Errorf("%s: %q, want %q", key, got, want)
		}
	}
	for _, name := range []string{"+1", "heart", "tada", "eyes", "white_check_mark", "rocket"} {
		k, ok := b.reactionKey(name)
		back, _ := b.reactionName(k)
		if !ok || back != name {
			t.Errorf("%s -> %s -> %s", name, k, back)
		}
	}
}

func TestSystemEmoji(t *testing.T) {
	if _, err := os.Stat(appleEmoji); err != nil {
		t.Skip("not a Mac")
	}
	none := 0
	list := emoji.StandardList()
	for _, e := range list {
		data, ok := Emoji(emoji.URL(e.Unicode, ""))
		if !ok {
			none++
			continue
		}
		if _, err := png.DecodeConfig(bytes.NewReader(data)); err != nil {
			t.Fatalf("%s: %v", e.Names[0], err)
		}
	}
	t.Logf("%d of %d without a picture", none, len(list))
	if none > len(list)/20 {
		t.Errorf("%d of %d emoji have no picture", none, len(list))
	}
}

func TestBeginsNewChat(t *testing.T) {
	b, p, call := serveRemote(t)
	ctx := context.Background()
	if err := b.poll(ctx, false); err != nil {
		t.Fatal(err)
	}
	const conv = "19:novo@thread.v2"
	p.mu.Lock()
	p.answer["/teams/users/me/chats/"+conv] = `{"id":"` + conv + `","title":"Projeto novo","chatType":"chat","members":[{"mri":"8:orgid:me"},{"mri":"8:orgid:ana"},{"mri":"8:orgid:bia"}]}`
	p.answer["/v1/users/ME/conversations?"] = `{"conversations":[{"id":"` + conv + `","lastMessage":{"id":"1700000050000","messagetype":"Text","content":"começou","from":"8:orgid:ana"}}]}`
	p.mu.Unlock()
	if err := b.poll(ctx, false); err != nil {
		t.Fatal(err)
	}
	id, ok := b.idOf(conv)
	if !ok {
		t.Fatal("the new chat didn't come")
	}
	if m, ok := b.Session().World.Message(id, "1700000050.000000"); !ok || !strings.Contains(m.Text, "começou") {
		t.Errorf("its message: %+v", m)
	}
	if r := call("conversations.info", "channel", id); r["ok"] != true {
		t.Errorf("info: %v", r)
	}
}

func TestMessageParts(t *testing.T) {
	var m rawMessage
	raw := `{"id":"1700000000000","from":"8:orgid:ana","messagetype":"RichText/Html","content":"<p>veja</p>","properties":{
		"pinned":"{\"creatorId\":\"\",\"pinnedTime\":1700000005000}",
		"files":"[{\"id\":\"1\",\"fileName\":\"plano.xlsx\",\"fileType\":\"xlsx\",\"objectUrl\":\"https://contoso.example/plano.xlsx\"}]",
		"links":"[{\"url\":\"https://www.contoso.example/x\",\"previewenabled\":true,\"preview\":{\"title\":\"Página\",\"description\":\"sobre\"}},{\"url\":\"https://contoso.example/y\",\"preview\":{}}]"}}`
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	x, _, ok := m.message()
	if !ok || x.pinned != 1700000005 || len(x.Files) != 1 || !x.Files[0].IsExternal || x.Files[0].Name != "plano.xlsx" {
		t.Errorf("%+v", x)
	}
	if len(x.Attachments) != 1 || x.Attachments[0].Title != "Página" || x.Attachments[0].ServiceName != "contoso.example" {
		t.Errorf("preview: %+v", x.Attachments)
	}
	rec := rawMessage{MessageType: "RichText/Media_CallRecording", Content: `<URIObject><RecordingStatus status="Success"></RecordingStatus><a href="https://contoso.example/v">Play</a></URIObject>`}
	if c, _, ok := rec.message(); !ok || !strings.Contains(c.Content, "https://contoso.example/v") {
		t.Errorf("recording: %+v", c)
	}
}

func TestSearchAndActivity(t *testing.T) {
	b, p, call := serveRemote(t)
	p.mu.Lock()
	p.answer["POST /searchservice/api/v2/query"] = `{"EntitySets":[{"ResultSets":[{"Results":[{"HitHighlightedSummary":"o <c0>contrato</c0> &amp; anexos","Source":{"ClientThreadId":"` + chatID + `","InternetMessageId":"1699990000000","From":{"MRI":"8:orgid:ana","EmailAddress":{"Name":"Ana Modelo"}}}}]}]}]}`
	p.answer["conversations/48:notifications/messages"] = `{"messages":[
		{"id":"1","properties":{"isread":"false","activity":{"activityType":"mentionInChat","sourceThreadId":"19:t@thread.tacv2","sourceMessageId":1700000005000,"sourceReplyChainId":1700000004000,"sourceUserId":"8:orgid:ana","sourceUserImDisplayName":"Ana Modelo"}}},
		{"id":"2","properties":{"isread":"true","activity":{"activityType":"reactionInChat","activitySubtype":"heart","sourceThreadId":"` + chatID + `","sourceMessageId":1700000001000,"sourceUserId":"8:orgid:ana"}}}]}`
	p.mu.Unlock()
	r := call("search.modules.messages", "query", "contrato", "tack_rest", "1")
	items := r["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["messages"].([]any)[0].(map[string]any)["text"] != "o contrato &amp; anexos" {
		t.Errorf("search: %v", items)
	}
	b.Catchup(context.Background())
	kinds := map[string]bool{}
	for _, x := range call("activity.feed", "limit", "50")["items"].([]any) {
		kinds[x.(map[string]any)["item"].(map[string]any)["type"].(string)] = true
	}
	if !kinds["at_user"] || !kinds["message_reaction"] {
		t.Errorf("activity: %v", kinds)
	}
}

func TestSettingsAreKept(t *testing.T) {
	path := t.TempDir() + "/state.json"
	b, _, call := serveRemote(t)
	b.Keep(path)
	dm := b.byConv[chatID]
	call("conversations.history", "channel", dm)
	call("users.prefs.set", "name", "messages_theme", "value", "dense")
	call("saved.add", "item_type", "message", "item_id", dm, "ts", "1700000002.000000")
	b.save()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "oi") && strings.Contains(string(raw), "<p>") {
		t.Error("the settings file has messages in it")
	}
	c, _, call2 := serveRemote(t)
	c.Keep(path)
	if v := call2("users.prefs.get")["prefs"].(map[string]any)["messages_theme"]; v != "dense" {
		t.Errorf("pref: %v", v)
	}
	if s := call2("saved.list")["saved_items"]; s == nil || len(s.([]any)) != 1 {
		t.Errorf("saved: %v", s)
	}
}

// The font's pictures are some 180 MB: reading one emoji mustn't load them.
func TestSystemEmojiMemory(t *testing.T) {
	if _, err := os.Stat(appleEmoji); err != nil {
		t.Skip("not a Mac")
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	e, err := newEmojiFont(appleEmoji)
	if err != nil {
		t.Fatal(err)
	}
	defer e.f.Close()
	if _, ok := e.png([]rune{0x1f44d}); !ok {
		t.Error("no picture")
	}
	runtime.ReadMemStats(&after)
	if mb := (after.TotalAlloc - before.TotalAlloc) >> 20; mb > 40 {
		t.Errorf("opening the font allocated %d MB", mb)
	}
}
