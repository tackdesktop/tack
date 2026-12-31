package teams

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"log"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/demo"
)

// The buttons of app cards. A click goes to the app through Teams, as its own
// client sends it; what the app answers shows here: a changed card, a note
// only the viewer sees, or a form.

// cardAct is what a card's button does.
type cardAct struct {
	Conv, Msg string
	Root      string // the post of a channel it is under, itself for a post
	Bot       string // the app's bot: a GUID
	Title     string
	Execute   bool
	Task      bool // the button of a form the app sent as an answer
	ID, Verb  string
	Data      map[string]any
	Form      []map[string]any // the card's inputs, which go with the click
	Intro     []any            // what a form says above them
	Send      string           // the button of the form
	QuickPoll bool
	Alone     bool // the inputs don't go with it
}

func (a cardAct) key() string {
	raw, _ := json.Marshal(a)
	return slackID("K", string(raw))
}

var botGUID = regexp.MustCompile(`^28:([0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12})$`)

// actOf reads a card's Action.Submit or Action.Execute.
func actOf(x map[string]any) (cardAct, bool) {
	a := cardAct{Title: str(x, "title"), ID: str(x, "id"), Verb: str(x, "verb"), Execute: str(x, "type") == "Action.Execute"}
	a.Data, _ = x["data"].(map[string]any)
	if a.Data == nil {
		if x["data"] != nil { // text and lists: nothing here sends those
			return a, false
		}
		a.Data = map[string]any{}
	}
	if on, ok := x["isEnabled"].(bool); ok && !on || a.Title == "" {
		return a, false
	}
	if in, _ := a.Data["data"].(map[string]any); strings.HasPrefix(str(in, "Type"), "QuickPoll.") {
		a.QuickPoll = true
	}
	switch set, _ := a.Data["msteams"].(map[string]any); strings.ToLower(str(set, "type")) {
	case "", "messageback", "imback", "task/fetch", "invoke":
		return a, true
	}
	return a, false // a sign-in and the like: Teams' own
}

// payload is what goes to the app, with what the viewer filled in.
func (a cardAct) payload(values map[string]any) (name string, value any) {
	data := map[string]any{}
	for k, v := range a.Data {
		data[k] = v
	}
	for k, v := range values {
		data[k] = v
	}
	set, _ := data["msteams"].(map[string]any)
	context := obj{"theme": "dark"}
	switch {
	case a.Task:
		return "task/submit", obj{"data": data, "context": context}
	case a.Execute:
		act := obj{"type": "Action.Execute", "verb": a.Verb, "data": data}
		if a.ID != "" {
			act["id"] = a.ID
		}
		return "adaptiveCard/action", obj{"action": act, "trigger": "manual"}
	case a.QuickPoll:
		delete(data, "msteams")
		more, _ := set["value"].(map[string]any)
		for k, v := range more {
			if _, has := data[k]; !has {
				data[k] = v
			}
		}
		return "", data
	case strings.EqualFold(str(set, "type"), "task/fetch"):
		delete(data, "msteams")
		data["type"] = "task/fetch"
		return "task/fetch", obj{"data": data, "context": context}
	case strings.EqualFold(str(set, "type"), "invoke"):
		if in, _ := set["value"].(map[string]any); str(in, "type") != "" {
			return str(in, "type"), in
		}
	case set["value"] != nil:
		return "messageback", set["value"]
	}
	return "messageback", data
}

// ---- requests ----

var (
	invokePath = regexp.MustCompile(`^/api/chatsvc/[a-z0-9-]+/v1/agents/28(:|%3A)[0-9a-fA-F-]{36}/invoke$`)
	appsPath   = regexp.MustCompile(`^/api/mt/[a-z0-9/-]+/beta/(teams|users)/apps/aggregatedEntitlements$`)
)

func allowedApps(method string, u *url.URL) bool {
	p := u.EscapedPath()
	return method == "POST" && u.RawQuery == "" && (invokePath.MatchString(p) || appsPath.MatchString(p))
}

const userToken = "@@tack-user-token@@" // the page puts the token in

type appAnswer struct {
	Status flexInt         `json:"statusCode"`
	Type   string          `json:"type"`
	Value  json.RawMessage `json:"value"`
	Task   *struct {
		Type  string          `json:"type"`
		Value json.RawMessage `json:"value"`
	} `json:"task"`
}

func (r *Remote) invoke(ctx context.Context, a cardAct, app string, values map[string]any) (appAnswer, error) {
	name, value := a.payload(values)
	body := obj{"appId": app, "messageType": "RichText/Media_Card", "value": value, "imdisplayname": r.me.Name, "userAadToken": userToken,
		"serverMessageId": a.Msg, "conversation": obj{"id": a.place()}}
	if name != "" {
		body["name"] = name
	}
	var raw json.RawMessage
	err := r.ask(ctx, request{what: "botão do card", method: "POST", aud: audIC3, url: r.chat + "/v1/agents/28%3A" + a.Bot + "/invoke", body: body, userToken: true,
		headers: obj{"x-ms-migration": "True", "behavioroverride": "redirectAs404"}}, &raw)
	var res appAnswer
	_ = json.Unmarshal(raw, &res) // most apps answer with nothing, or a word
	return res, err
}

// place is where the app's answer goes: in a channel, under the post.
func (a cardAct) place() string {
	if a.Root == "" {
		return a.Conv
	}
	return a.Conv + ";messageid=" + a.Root
}

// appOf is the app a bot belongs to: Teams wants both in a click.
func (b *Bridge) appOf(ctx context.Context, ch, conv, bot string) (string, error) {
	b.media1.Lock()
	id := b.botApps[bot]
	b.media1.Unlock()
	if id != "" {
		return id, nil
	}
	r := b.remote
	var asks []request
	if _, t, ok := b.channel(ch); ok {
		asks = append(asks, request{method: "POST", url: r.mt + "/beta/teams/apps/aggregatedEntitlements", body: []string{t.ID}})
	} else {
		asks = append(asks, request{method: "GET", url: r.mt + "/beta/chats/" + url.PathEscape(conv) + "/apps/chatentitlements"})
	}
	asks = append(asks, request{method: "POST", url: r.mt + "/beta/users/apps/aggregatedEntitlements", body: []string{}})
	var failed error
	for _, q := range asks {
		q.what, q.aud = "aplicativos", audSpaces
		var res struct {
			Value struct {
				Definitions json.RawMessage `json:"definitions"`
			} `json:"value"`
		}
		if err := r.ask(ctx, q, &res); err != nil {
			failed = err
			continue
		}
		type definition struct {
			ID   string `json:"id"`
			Bots []struct {
				ID string `json:"id"`
			} `json:"bots"`
		}
		var list []definition
		if json.Unmarshal(res.Value.Definitions, &list) != nil {
			var byID map[string]definition
			_ = json.Unmarshal(res.Value.Definitions, &byID)
			for _, d := range byID {
				list = append(list, d)
			}
		}
		for _, d := range list {
			for _, x := range d.Bots {
				if strings.EqualFold(strings.TrimPrefix(x.ID, "28:"), bot) {
					b.media1.Lock()
					b.botApps[bot] = d.ID
					b.media1.Unlock()
					return d.ID, nil
				}
			}
		}
	}
	if failed == nil {
		failed = fmt.Errorf("teams: aplicativo do card não encontrado")
	}
	return "", failed
}

// ---- clicks ----

const (
	doCard   = "tack_do" // + a number: Slack wants each button's id to be its own
	maxActs  = 5000
	formWait = 10 * time.Minute
)

// keepActs remembers what the buttons of a message do.
func (b *Bridge) keepActs(as map[string]cardAct) {
	if len(as) == 0 {
		return
	}
	b.media1.Lock()
	defer b.media1.Unlock()
	if len(b.acts) > maxActs {
		clear(b.acts)
	}
	for k, a := range as {
		b.acts[k] = a
	}
}

// press is a click on a card's button.
func (b *Bridge) press(ch, ts, key, token string) {
	b.media1.Lock()
	a, ok := b.acts[key]
	busy := b.pressed[key]
	form := len(a.Form)+len(a.Intro) > 0
	if ok && !busy && !form {
		b.pressed[key] = true
	}
	b.media1.Unlock()
	switch {
	case !ok: // from before the app was opened, say
		b.openInTeams(ch, ts)
		return
	case busy:
		return
	case !b.remote.write:
		b.whisper(ch, ts, tr("O Tack está em modo só leitura: nada foi enviado."))
		return
	case form:
		b.openForm(ch, ts, token, a)
		return
	}
	defer func() {
		b.media1.Lock()
		delete(b.pressed, key)
		b.media1.Unlock()
	}()
	b.perform(ch, ts, token, a, nil)
}

func (b *Bridge) perform(ch, ts, token string, a cardAct, values map[string]any) {
	ctx, cancel := context.WithTimeout(b.ctx, 40*time.Second)
	defer cancel()
	app, err := b.appOf(ctx, ch, a.Conv, a.Bot)
	var res appAnswer
	if err == nil {
		res, err = b.remote.invoke(ctx, a, app, values)
	}
	if err != nil {
		log.Printf("teams: %v", err)
		b.whisper(ch, ts, "“"+escape(a.Title)+tr("” não chegou ao aplicativo. Tente de novo ou responda no Teams."))
		return
	}
	text := func(raw json.RawMessage) string {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return s
		}
		var o map[string]any
		_ = json.Unmarshal(raw, &o)
		return str(o, "message")
	}
	switch {
	case res.Task != nil && res.Task.Type == "continue":
		if !b.taskForm(ch, ts, token, a, res.Task.Value) {
			b.whisper(ch, ts, tr("O aplicativo respondeu com uma tela que só abre no Teams."))
			b.openInTeams(ch, ts)
		}
	case res.Task != nil:
		if s := text(res.Task.Value); s != "" {
			b.whisper(ch, ts, cardText(s))
		}
	case res.Status >= 400:
		log.Printf("teams: o aplicativo respondeu %d ao botão", res.Status)
		b.whisper(ch, ts, strings.TrimSpace(say("The app refused “", "O aplicativo recusou “")+escape(a.Title)+"”. "+cardText(clip(text(res.Value), 300))))
	case strings.HasSuffix(res.Type, "activity.message"):
		if s := text(res.Value); s != "" {
			b.whisper(ch, ts, cardText(s))
		}
	}
	// the app changes its card or posts a moment later
	go func() {
		for _, d := range []time.Duration{500 * time.Millisecond, 2 * time.Second, 4 * time.Second} {
			select {
			case <-b.ctx.Done():
				return
			case <-time.After(d):
				_ = b.refresh(b.ctx, a.Conv)
				b.again(ch, a)
			}
		}
	}()
}

// again reads a post with its replies: the card may be older than what
// refresh reads.
func (b *Bridge) again(ch string, a cardAct) {
	if a.Root == "" {
		return
	}
	if p, err := b.remote.messages(b.ctx, b.remote.messagesURL(a.Conv, a.Root, 20)); err == nil {
		_ = b.sync(ch, p.messages)
	}
}

// whisper is a note only the viewer sees, where they clicked.
func (b *Bridge) whisper(ch, ts, text string) {
	thread := ""
	if m, ok := b.sess.World.Message(ch, ts); ok && m.ThreadTS != "" && m.ThreadTS != ts {
		thread = m.ThreadTS
	}
	b.sess.World.Whisper(ch, thread, appID, text)
}

// ---- forms ----

type openedForm struct {
	ch, ts string
	act    cardAct
	send   func(formState) (wrong map[string]string) // not a card's: what it does
	back   string                                    // the button that leaves it
	time   *timeForm                                 // it can look for a time
	at     time.Time
}

func pt(s string, n int) obj { return obj{"type": "plain_text", "text": clip(s, n), "emoji": true} }

// openForm asks for a card's inputs in a modal.
func (b *Bridge) openForm(ch, ts, token string, a cardAct) {
	var blocks []any
	if raw, err := json.Marshal(a.Intro); err == nil {
		_ = json.Unmarshal(bytes.ReplaceAll(raw, []byte(cardPic), []byte(b.base+"img/teams/media/")), &blocks)
	}
	for i, x := range blocks {
		if o, ok := x.(map[string]any); ok {
			o["block_id"] = "say" + strconv.Itoa(i)
		}
	}
	for i, in := range a.Form {
		blocks = append(blocks, inputBlock(i, in))
	}
	b.show(token, a.Title, or(a.Send, tr("Enviar")), blocks, openedForm{ch: ch, ts: ts, act: a})
}

// show opens a modal for f.
func (b *Bridge) show(token, title, send string, blocks []any, f openedForm) {
	f.at = time.Now()
	id := slackID("V", title+strconv.FormatInt(f.at.UnixNano(), 10))
	b.media1.Lock()
	for k, old := range b.forms {
		if time.Since(old.at) > formWait {
			delete(b.forms, k)
		}
	}
	b.forms[id] = f
	b.media1.Unlock()
	b.sess.World.OpenView(token, b.view(id, title, send, blocks, f))
}

func (b *Bridge) view(id, title, send string, blocks []any, f openedForm) obj {
	bot := ""
	if f.ch == calConv {
		bot = "B0TACKCALEN" // the client sends clicks only of an app's form
	}
	return obj{"id": id, "root_view_id": id, "type": "modal", "app_id": "", "bot_id": bot, "team_id": demo.TeamID, "hash": strconv.FormatInt(time.Now().UnixNano(), 36), "callback_id": "tack_form",
		"title": pt(named(title), 24), "submit": pt(named(send), 24), "close": pt(or(f.back, tr("Cancelar")), 24), "blocks": blocks, "state": obj{"values": obj{}}}
}

// taskForm shows a form the app answered with; false for one that is a page.
func (b *Bridge) taskForm(ch, ts, token string, from cardAct, raw json.RawMessage) bool {
	var v struct {
		Title string          `json:"title"`
		Card  json.RawMessage `json:"card"`
	}
	if json.Unmarshal(raw, &v) != nil || len(v.Card) == 0 {
		return false
	}
	var c struct {
		Content json.RawMessage `json:"content"`
	}
	_ = json.Unmarshal(v.Card, &c)
	if len(c.Content) == 0 {
		c.Content = v.Card
	}
	w := cardWriter{from: from}
	w.adaptive(cardBody(c.Content))
	for _, a := range w.asks {
		if a.Bot == "" {
			continue
		}
		a.Task, a.Form, a.Intro, a.Send = true, w.inputs, w.blocks, a.Title
		if v.Title != "" {
			a.Title = v.Title
		}
		b.openForm(ch, ts, token, a)
		return true
	}
	return false
}

// cardBody decodes a card, or one inside a string, with its numbers as
// written: ids don't fit a float.
func cardBody(raw json.RawMessage) map[string]any {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		raw = json.RawMessage(s)
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var o map[string]any
	_ = d.Decode(&o)
	return o
}

func text(o map[string]any, k string) string {
	switch v := o[k].(type) {
	case string:
		return v
	case json.Number:
		return v.String()
	case bool:
		return strconv.FormatBool(v)
	}
	return ""
}

func isTrue(o map[string]any, k string) bool { v, _ := o[k].(bool); return v }

func or(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

func inputBlock(i int, in map[string]any) obj {
	label := or(str(in, "label"), str(in, "title"), str(in, "placeholder"), str(in, "id"))
	el := obj{"action_id": "v"}
	hint := func() {
		if p := str(in, "placeholder"); p != "" {
			el["placeholder"] = pt(p, 150)
		}
	}
	first := text(in, "value")
	switch str(in, "type") {
	case "Input.Date":
		el["type"] = "datepicker"
		if _, err := time.Parse("2006-01-02", first); err == nil {
			el["initial_date"] = first
		}
	case "Input.Time":
		el["type"] = "timepicker"
		if _, err := time.Parse("15:04", first); err == nil {
			el["initial_time"] = first
		}
	case "Input.Toggle":
		one := obj{"text": pt(or(str(in, "title"), label), 75), "value": "on"}
		el["type"], el["options"] = "checkboxes", []any{one}
		if first != "" && first == or(text(in, "valueOn"), "true") {
			el["initial_options"] = []any{one}
		}
	case "Input.ChoiceSet":
		multi := isTrue(in, "isMultiSelect")
		chosen := []string{first}
		if multi {
			chosen = strings.Split(first, ",")
		}
		var all, on []any
		for j, c := range items(in["choices"]) {
			o := obj{"text": pt(or(str(c, "title"), text(c, "value")), 75), "value": strconv.Itoa(j)}
			all = append(all, o)
			if first != "" && slices.Contains(chosen, text(c, "value")) {
				on = append(on, o)
			}
		}
		el["options"], el["type"] = all, "static_select"
		hint()
		if multi {
			el["type"] = "multi_static_select"
			if len(on) > 0 {
				el["initial_options"] = on
			}
		} else if len(on) > 0 {
			el["initial_option"] = on[0]
		}
	default:
		el["type"], el["multiline"] = "plain_text_input", isTrue(in, "isMultiline")
		hint()
		if first != "" {
			el["initial_value"] = first
		}
		if n, err := strconv.Atoi(text(in, "maxLength")); err == nil && n > 0 && n <= 3000 {
			el["max_length"] = n
		}
	}
	return obj{"type": "input", "block_id": "in" + strconv.Itoa(i), "optional": !isTrue(in, "isRequired"), "label": pt(html.UnescapeString(label), 2000), "element": el}
}

// filled reads the viewer's answers out of a modal's state, by input id, and
// what is wrong with them, by block.
func filled(form []map[string]any, state json.RawMessage) (values map[string]any, wrong map[string]string) {
	var s struct {
		Values map[string]map[string]struct {
			Value    *string                  `json:"value"`
			Date     *string                  `json:"selected_date"`
			Time     *string                  `json:"selected_time"`
			Selected *struct{ Value string }  `json:"selected_option"`
			Many     []struct{ Value string } `json:"selected_options"`
		} `json:"values"`
	}
	_ = json.Unmarshal(state, &s)
	values, wrong = map[string]any{}, map[string]string{}
	for i, in := range form {
		block := "in" + strconv.Itoa(i)
		v := s.Values[block]["v"]
		got := ""
		for _, p := range []*string{v.Value, v.Date, v.Time} {
			if p != nil {
				got = *p
			}
		}
		choices := items(in["choices"])
		pick := func(at string) string {
			if j, err := strconv.Atoi(at); err == nil && j >= 0 && j < len(choices) {
				return text(choices[j], "value")
			}
			return ""
		}
		switch str(in, "type") {
		case "Input.Toggle":
			got = or(text(in, "valueOff"), "false")
			if len(v.Many) > 0 {
				got = or(text(in, "valueOn"), "true")
			}
		case "Input.ChoiceSet":
			if v.Selected != nil {
				got = pick(v.Selected.Value)
			}
			var many []string
			for _, o := range v.Many {
				many = append(many, pick(o.Value))
			}
			if len(many) > 0 {
				got = strings.Join(many, ",")
			}
		case "Input.Number":
			got = strings.TrimSpace(strings.Replace(got, ",", ".", 1))
			if _, err := strconv.ParseFloat(got, 64); got != "" && err != nil {
				wrong[block] = tr("Escreva um número.")
			}
		case "Input.Text":
			if re, err := regexp.Compile(str(in, "regex")); err == nil && got != "" && str(in, "regex") != "" && !re.MatchString(got) {
				wrong[block] = or(str(in, "errorMessage"), tr("Este valor não é aceito."))
			}
		}
		if isTrue(in, "isRequired") && strings.TrimSpace(got) == "" {
			wrong[block] = or(str(in, "errorMessage"), tr("Preencha este campo."))
		}
		values[str(in, "id")] = got
	}
	return values, wrong
}

// submitted is a form sent; what is wrong stays in the modal.
func (b *Bridge) submitted(view string, state json.RawMessage) (wrong map[string]string, known bool) {
	b.media1.Lock()
	f, ok := b.forms[view]
	b.media1.Unlock()
	if !ok {
		return nil, false
	}
	if f.send != nil {
		b.media1.Lock()
		busy := b.pressed[view]
		b.pressed[view] = true
		b.media1.Unlock()
		if busy {
			return map[string]string{}, true
		}
		var s formState
		s.read(state)
		wrong = f.send(s)
		b.media1.Lock()
		if f.time != nil && f.time.turn > 0 { // where the form has them now
			for _, id := range []string{"day", "time"} {
				if w, ok := wrong[id]; ok {
					delete(wrong, id)
					wrong[turned(id, f.time.turn)] = w
				}
			}
		}
		if delete(b.pressed, view); len(wrong) == 0 {
			delete(b.forms, view)
		}
		b.media1.Unlock()
		return wrong, true
	}
	values, wrong := filled(f.act.Form, state)
	if len(wrong) > 0 {
		return wrong, true
	}
	b.media1.Lock()
	delete(b.forms, view)
	b.media1.Unlock()
	go b.perform(f.ch, f.ts, "", f.act, values)
	return nil, true
}
