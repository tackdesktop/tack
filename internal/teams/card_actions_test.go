package teams

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/some-du6e/clack/internal/slack"
)

const botID = "11111111-2222-3333-4444-555555555555"

// cardIn puts a card in the chat and returns its buttons, by their text.
func cardIn(t *testing.T, b *Bridge, p *fakePage, card map[string]any) (ch, ts string, buttons map[string]map[string]any) {
	t.Helper()
	c, _ := json.Marshal(card)
	list, _ := json.Marshal([]any{map[string]any{"contentType": "application/vnd.microsoft.card.adaptive", "content": string(c)}})
	m, _ := json.Marshal(map[string]any{"messages": []any{map[string]any{"id": "1700000300000", "messagetype": "RichText/Html", "content": "", "from": "https://x/contacts/28:" + botID,
		"imdisplayname": "Alarmes", "conversationLink": "https://x/conversations/" + chatID, "properties": map[string]any{"cards": string(list)}}}})
	p.set("conversations/"+chatID+"/messages", string(m))
	p.set("/beta/chats/"+chatID+"/apps/chatentitlements", `{"value":{"definitions":[{"id":"app-outro","bots":[{"id":"x"}]},{"id":"app-1","bots":[{"id":"`+botID+`"}]}]}}`)
	ch, _ = b.idOf(chatID)
	if err := b.refresh(context.Background(), chatID); err != nil {
		t.Fatal(err)
	}
	ts = "1700000300.000000"
	msg, ok := b.sess.World.Message(ch, ts)
	if !ok || len(msg.Attachments) != 1 {
		t.Fatalf("no card: %+v", msg)
	}
	return ch, ts, buttonsOf(t, msg)
}

func buttonsOf(t *testing.T, m slack.Message) map[string]map[string]any {
	var blocks []map[string]any
	if err := json.Unmarshal(m.Attachments[0].Blocks, &blocks); err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]any{}
	for _, bl := range blocks {
		if bl["type"] == "actions" {
			for _, e := range items(bl["elements"]) {
				out[e["text"].(map[string]any)["text"].(string)] = e
			}
		}
	}
	return out
}

func invoked(p *fakePage) (urls []string, bodies []map[string]any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, a := range p.asked {
		if strings.Contains(a, "/invoke") {
			var o map[string]any
			_ = json.Unmarshal([]byte(p.sent[i]), &o)
			urls, bodies = append(urls, a), append(bodies, o)
		}
	}
	return urls, bodies
}

func TestCardButton(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	p.set("POST /invoke", `"Accepted"`)
	ch, ts, bs := cardIn(t, b, p, map[string]any{"type": "AdaptiveCard", "body": []any{map[string]any{"type": "TextBlock", "text": "Alarme"}}, "actions": []any{
		map[string]any{"type": "Action.Submit", "title": "Assumir", "style": "positive", "data": map[string]any{"action": "ack", "n": json.Number("12345678901234567890")}},
		map[string]any{"type": "Action.Execute", "title": "Resolver", "verb": "resolve", "data": map[string]any{"id": "a1"}},
		map[string]any{"type": "Action.ShowCard", "title": "Mais"}}})
	if len(bs) != 3 || bs["Assumir"]["style"] != "primary" || bs["Responder no Teams"] == nil {
		t.Fatalf("buttons %v", bs)
	}
	click := func(name string) {
		a, _ := json.Marshal([]any{bs[name]})
		call("blocks.actions", "actions", string(a), "client_token", "web-1", "container", `{"channel_id":"`+ch+`","message_ts":"`+ts+`"}`)
	}
	click("Assumir")
	eventually(t, "the click reached no app", func() bool { u, _ := invoked(p); return len(u) == 1 })
	click("Resolver")
	eventually(t, "the second click reached no app", func() bool { u, _ := invoked(p); return len(u) == 2 })
	urls, bodies := invoked(p)
	if !strings.HasSuffix(urls[0], "/v1/agents/28:"+botID+"/invoke") {
		t.Errorf("sent to %s", urls[0])
	}
	first, second := bodies[0], bodies[1]
	if first["name"] != "messageback" || first["appId"] != "app-1" || first["serverMessageId"] != "1700000300000" || first["userAadToken"] != userToken ||
		first["conversation"].(map[string]any)["id"] != chatID || first["value"].(map[string]any)["action"] != "ack" {
		t.Errorf("submit went as %v", first)
	}
	act, _ := second["value"].(map[string]any)["action"].(map[string]any)
	if second["name"] != "adaptiveCard/action" || act["verb"] != "resolve" || act["data"].(map[string]any)["id"] != "a1" {
		t.Errorf("execute went as %v", second)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if s := strings.Join(p.sent, "\n"); !strings.Contains(s, `"n":12345678901234567890`) {
		t.Error("a long number changed on the way")
	}
}

// In a channel the app answers under the post its card is in.
func TestCardButtonInChannel(t *testing.T) {
	list, _ := json.Marshal([]any{map[string]any{"contentType": "application/vnd.microsoft.card.adaptive", "content": `{"type":"AdaptiveCard","actions":[{"type":"Action.Submit","title":"Assumir"}]}`}})
	for link, want := range map[string]string{teamID: teamID + ";messageid=1700000300000", teamID + ";messageid=1700000200000": teamID + ";messageid=1700000200000", chatID: chatID} {
		_, acts, _ := cardsAndActs(rawMessage{ID: "1700000300000", From: "28:" + botID, ConversationLink: "https://x/conversations/" + link, Properties: map[string]json.RawMessage{"cards": list}})
		if len(acts) != 1 {
			t.Fatalf("%d buttons", len(acts))
		}
		for _, a := range acts {
			if a.place() != want {
				t.Errorf("%s answers in %s", link, a.place())
			}
		}
	}
}

// A click changes nothing in read-only mode.
func TestCardButtonReadOnly(t *testing.T) {
	b, p, call := serveRemote(t)
	ch, ts, bs := cardIn(t, b, p, map[string]any{"type": "AdaptiveCard", "actions": []any{map[string]any{"type": "Action.Submit", "title": "Assumir"}}})
	a, _ := json.Marshal([]any{bs["Assumir"]})
	call("blocks.actions", "actions", string(a), "container", `{"channel_id":"`+ch+`","message_ts":"`+ts+`"}`)
	b.press(ch, ts, bs["Assumir"]["value"].(string), "")
	if u, _ := invoked(p); len(u) != 0 {
		t.Errorf("sent %v", u)
	}
}

// A card with inputs asks for them in a form, and so does an app that
// answers a click with one.
func TestCardForm(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	inputs := []any{map[string]any{"type": "Input.Text", "id": "nota", "label": "Nota", "isRequired": true, "isMultiline": true}, map[string]any{"type": "Input.ChoiceSet", "id": "estado", "value": "b", "choices": []any{map[string]any{"title": "Aberto", "value": "a"}, map[string]any{"title": "Fechado", "value": "b"}}},
		map[string]any{"type": "Input.Toggle", "id": "avisar", "title": "Avisar", "valueOn": "sim", "valueOff": "nao"}, map[string]any{"type": "Input.Number", "id": "n"}}
	task, _ := json.Marshal(map[string]any{"task": map[string]any{"type": "continue", "value": map[string]any{"title": "Outra", "card": map[string]any{"contentType": "x", "content": map[string]any{
		"type": "AdaptiveCard", "body": inputs[:1], "actions": []any{map[string]any{"type": "Action.Submit", "title": "Gravar", "data": map[string]any{"k": 1}}}}}}}})
	p.set("POST /invoke", string(task))
	ch, ts, bs := cardIn(t, b, p, map[string]any{"type": "AdaptiveCard", "body": inputs, "actions": []any{map[string]any{"type": "Action.Submit", "title": "Salvar", "data": map[string]any{"action": "note"}}}})
	form := func() (id string) {
		eventually(t, "no form", func() bool {
			b.media1.Lock()
			defer b.media1.Unlock()
			for id = range b.forms {
			}
			return len(b.forms) == 1
		})
		return id
	}
	b.press(ch, ts, bs["Salvar"]["value"].(string), "web-1")
	id := form()
	if r := call("views.submit", "view_id", id, "state", `{"values":{"in0":{"v":{"value":" "}},"in3":{"v":{"value":"x"}}}}`); r["error"] != "validation_failed" || len(r["errors"].(map[string]any)) != 2 {
		t.Fatalf("an empty form was taken: %v", r)
	}
	if r := call("views.submit", "view_id", id, "state", `{"values":{"in0":{"v":{"value":"feito"}},"in1":{"v":{"selected_option":{"value":"0"}}},"in2":{"v":{"selected_options":[{"value":"on"}]}},"in3":{"v":{"value":"1,5"}}}}`); r["ok"] != true {
		t.Fatal(r)
	}
	eventually(t, "the form went nowhere", func() bool { u, _ := invoked(p); return len(u) == 1 })
	_, bodies := invoked(p)
	v := bodies[0]["value"].(map[string]any)
	if v["action"] != "note" || v["nota"] != "feito" || v["estado"] != "a" || v["avisar"] != "sim" || v["n"] != "1.5" {
		t.Errorf("sent %v", v)
	}
	id = form() // the app's own
	call("views.submit", "view_id", id, "state", `{"values":{"in0":{"v":{"value":"mais"}}}}`)
	eventually(t, "the app's form went nowhere", func() bool { u, _ := invoked(p); return len(u) == 2 })
	_, bodies = invoked(p)
	if bodies[1]["name"] != "task/submit" || bodies[1]["value"].(map[string]any)["data"].(map[string]any)["nota"] != "mais" {
		t.Errorf("the app's form went as %v", bodies[1])
	}
	if r := call("views.submit", "view_id", "VOUTRO"); r["error"] != "view_not_found" {
		t.Errorf("an unknown form: %v", r)
	}
}

// A part of a card that opens is a form, with the inputs of the card around it.
func TestCardPartThatOpens(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	p.set("POST /invoke", `{}`)
	part := func(actions ...any) map[string]any {
		return map[string]any{"type": "AdaptiveCard", "body": []any{map[string]any{"type": "TextBlock", "text": "Por quê?"}, map[string]any{"type": "Input.Text", "id": "motivo"}}, "actions": actions}
	}
	send := map[string]any{"type": "Action.Submit", "title": "Recusar mesmo", "data": map[string]any{"action": "no"}}
	ch, ts, bs := cardIn(t, b, p, map[string]any{"type": "AdaptiveCard", "body": []any{map[string]any{"type": "Input.Text", "id": "quem"}}, "actions": []any{
		map[string]any{"type": "Action.ShowCard", "title": "Recusar", "card": part(send)},
		map[string]any{"type": "Action.ShowCard", "title": "Duas saídas", "card": part(send, send)}}})
	if bs["Recusar"] == nil || bs["Duas saídas"] != nil || bs["Responder no Teams"] == nil {
		t.Fatalf("buttons %v", bs)
	}
	b.press(ch, ts, bs["Recusar"]["value"].(string), "web-1")
	b.media1.Lock()
	id := ""
	for id = range b.forms {
	}
	f := b.forms[id]
	b.media1.Unlock()
	if len(f.act.Form) != 2 || len(f.act.Intro) != 1 || f.act.Send != "Recusar mesmo" {
		t.Fatalf("form %+v", f.act)
	}
	call("views.submit", "view_id", id, "state", `{"values":{"in0":{"v":{"value":"eu"}},"in1":{"v":{"value":"caro"}}}}`)
	eventually(t, "the form went nowhere", func() bool { u, _ := invoked(p); return len(u) == 1 })
	_, bodies := invoked(p)
	if v := bodies[0]["value"].(map[string]any); v["action"] != "no" || v["quem"] != "eu" || v["motivo"] != "caro" {
		t.Errorf("sent %v", v)
	}
}
