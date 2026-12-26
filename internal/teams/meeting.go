package teams

import (
	"cmp"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Making and moving meetings, from two buttons over the agenda. Each opens a
// form; Outlook tells the guests.

const (
	calNew  = "tack_cal_new"
	calMove = "tack_cal_move"
	calDrop = "tack_cal_drop"
	events  = graph + "/me/events"
	calWall = "2006-01-02T15:04:05"
)

var calItem = regexp.MustCompile(`^/v1\.0/me/events/[^/]+$`)

// allowedCalendar is the rule for what the viewer writes in their calendar.
func allowedCalendar(method, path string) bool {
	return method == http.MethodPost && (path == "/v1.0/me/events" || calAnswer.MatchString(path)) || method == http.MethodPatch && calItem.MatchString(path)
}

// movable are the meetings the viewer made that haven't ended.
func movable(now time.Time, es []calEvent) (out []calEvent) {
	for _, e := range es {
		if e.Mine && !e.AllDay && !e.Cancelled && e.End.at().After(now) && len(out) < 100 {
			out = append(out, e)
		}
	}
	return out
}

func (b *Bridge) meetingButtons(now time.Time, es []calEvent) []any {
	if b.remote == nil || !b.remote.write {
		return nil
	}
	button := func(id, text string) obj {
		return obj{"type": "button", "action_id": id, "value": id, "text": pt(text, 60)}
	}
	all := []any{button(calNew, "Nova reunião")}
	if len(movable(now, es)) > 0 {
		all = append(all, button(calMove, "Mudar horário"), button(calDrop, "Cancelar reunião"))
	}
	return []any{obj{"type": "actions", "block_id": "calbuttons", "elements": all}}
}

func field(id, label string, needed bool, el obj) obj {
	el["action_id"] = "v"
	return obj{"type": "input", "block_id": id, "label": pt(label, 200), "optional": !needed, "element": el}
}

var lengths = []int{15, 30, 45, 60, 90, 120, 180, 240}

// whenFields ask for a day, a time and a length.
func whenFields(at time.Time, length int) []any {
	var opts []any
	var first obj
	for _, m := range lengths {
		text := strconv.Itoa(m) + " min"
		if m >= 60 {
			text = strings.TrimSuffix(strconv.FormatFloat(float64(m)/60, 'f', 1, 64), ".0") + " h"
		}
		o := obj{"text": pt(strings.Replace(text, ".", ",", 1), 75), "value": strconv.Itoa(m)}
		if opts = append(opts, o); m == length {
			first = o
		}
	}
	long := obj{"type": "static_select", "options": opts}
	if first != nil {
		long["initial_option"] = first
	}
	return []any{
		field("day", "Dia", true, obj{"type": "datepicker", "initial_date": at.Format("2006-01-02")}),
		field("time", "Começa às", true, obj{"type": "timepicker", "initial_time": at.Format("15:04")}),
		field("length", "Duração", true, long)}
}

// nextHalfHour is where a new meeting starts unless told otherwise.
func nextHalfHour(now time.Time) time.Time {
	return now.Truncate(time.Minute).Add(time.Duration(30-now.Minute()%30) * time.Minute)
}

func (b *Bridge) meetingForm(token, action string) {
	now := time.Now()
	if action == calNew {
		teams := obj{"text": pt("Reunião do Teams, com link", 75), "value": "on"}
		blocks := []any{field("title", "Título", true, obj{"type": "plain_text_input", "max_length": 250})}
		blocks = append(append(blocks, whenFields(nextHalfHour(now), 30)...),
			field("guests", "Convidados", false, obj{"type": "multi_users_select", "placeholder": pt("Escolha as pessoas", 150)}),
			field("online", "Onde", false, obj{"type": "checkboxes", "options": []any{teams}, "initial_options": []any{teams}}),
			field("text", "Descrição", false, obj{"type": "plain_text_input", "multiline": true, "max_length": 3000}))
		b.show(token, "Nova reunião", "Criar", blocks, openedForm{ch: calConv, send: b.makeMeeting})
		return
	}
	b.cal.mu.Lock()
	mine := movable(now, b.cal.events)
	b.cal.mu.Unlock()
	if len(mine) == 0 {
		return
	}
	var opts []any
	for i, e := range mine {
		opts = append(opts, obj{"text": pt(e.Start.at().In(now.Location()).Format("02/01 15:04")+"  "+titleOf(e), 75), "value": strconv.Itoa(i)})
	}
	which := field("which", "Reunião", true, obj{"type": "static_select", "options": opts, "placeholder": pt("Escolha a reunião", 150)})
	if action == calDrop {
		b.show(token, "Cancelar reunião", "Cancelar reunião", []any{which,
			field("text", "Mensagem para os convidados", false, obj{"type": "plain_text_input", "multiline": true, "max_length": 1000})},
			openedForm{ch: calConv, back: "Voltar", send: func(s formState) map[string]string { return b.dropMeeting(s, mine) }})
		return
	}
	blocks := append([]any{which}, whenFields(nextHalfHour(now), 0)...)
	blocks[3].(obj)["optional"] = true
	blocks[3].(obj)["hint"] = pt("Vazia, continua a mesma.", 100)
	b.show(token, "Mudar horário", "Mudar", blocks, openedForm{ch: calConv, send: func(s formState) map[string]string { return b.moveMeeting(s, mine) }})
}

// formState is what a modal has in it, by block.
type formState map[string]map[string]struct {
	Value  string        `json:"value"`
	Date   string        `json:"selected_date"`
	Time   string        `json:"selected_time"`
	Users  []string      `json:"selected_users"`
	Option *optionValue  `json:"selected_option"`
	Many   []optionValue `json:"selected_options"`
}

type optionValue struct {
	Value string `json:"value"`
}

func (s formState) number(block string) (int, bool) {
	o := s[block]["v"].Option
	if o == nil {
		return 0, false
	}
	n, err := strconv.Atoi(o.Value)
	return n, err == nil
}

// start is the day and time chosen, and what is wrong with them.
func (s formState) start() (at time.Time, wrong map[string]string) {
	at, err := time.ParseInLocation("2006-01-02 15:04", s["day"]["v"].Date+" "+s["time"]["v"].Time, time.Local)
	switch {
	case s["day"]["v"].Date == "":
		return at, map[string]string{"day": "Escolha o dia."}
	case err != nil:
		return at, map[string]string{"time": "Escolha a hora."}
	case at.Before(time.Now().Add(-5 * time.Minute)):
		return at, map[string]string{"time": "Este horário já passou."}
	}
	return at, nil
}

func calSpan(at time.Time, length time.Duration) obj {
	zone := localZone()
	return obj{"start": obj{"dateTime": at.Format(calWall), "timeZone": zone}, "end": obj{"dateTime": at.Add(length).Format(calWall), "timeZone": zone}}
}

func (b *Bridge) makeMeeting(s formState) map[string]string {
	title := strings.TrimSpace(s["title"]["v"].Value)
	if title == "" {
		return map[string]string{"title": "Dê um título."}
	}
	at, wrong := s.start()
	if wrong != nil {
		return wrong
	}
	length, ok := s.number("length")
	if !ok || length <= 0 {
		return map[string]string{"length": "Escolha a duração."}
	}
	ctx, cancel := b.writing()
	defer cancel()
	guests, missing := b.addresses(ctx, s["guests"]["v"].Users)
	if missing != "" {
		return map[string]string{"guests": "O Teams não informou o e-mail de " + missing + "."}
	}
	body := calSpan(at, time.Duration(length)*time.Minute)
	body["subject"], body["attendees"] = title, guests
	online := len(s["online"]["v"].Many) > 0
	if body["isOnlineMeeting"] = online; online {
		body["onlineMeetingProvider"] = "teamsForBusiness"
	}
	if t := strings.TrimSpace(s["text"]["v"].Value); t != "" {
		body["body"] = obj{"contentType": "text", "content": t}
	}
	if err := logged(b.remote.do(ctx, "nova reunião", http.MethodPost, audGraph, events, body, nil)); err != nil {
		return map[string]string{"title": "O Teams não criou a reunião. Confira no Outlook antes de tentar de novo."}
	}
	b.calendarChanged()
	return nil
}

func (b *Bridge) moveMeeting(s formState, mine []calEvent) map[string]string {
	i, ok := s.number("which")
	if !ok || i < 0 || i >= len(mine) {
		return map[string]string{"which": "Escolha a reunião."}
	}
	at, wrong := s.start()
	if wrong != nil {
		return wrong
	}
	length := mine[i].End.at().Sub(mine[i].Start.at())
	if n, ok := s.number("length"); ok && n > 0 {
		length = time.Duration(n) * time.Minute
	}
	ctx, cancel := b.writing()
	defer cancel()
	if err := logged(b.remote.do(ctx, "mudança de reunião", http.MethodPatch, audGraph, events+"/"+url.PathEscape(mine[i].ID), calSpan(at, length), nil)); err != nil {
		return map[string]string{"which": "O Teams não mudou a reunião. Tente de novo."}
	}
	b.calendarChanged()
	return nil
}

// dropMeeting cancels a meeting; Outlook tells the guests.
func (b *Bridge) dropMeeting(s formState, mine []calEvent) map[string]string {
	i, ok := s.number("which")
	if !ok || i < 0 || i >= len(mine) {
		return map[string]string{"which": "Escolha a reunião."}
	}
	ctx, cancel := b.writing()
	defer cancel()
	if err := logged(b.remote.do(ctx, "cancelamento de reunião", http.MethodPost, audGraph, events+"/"+url.PathEscape(mine[i].ID)+"/cancel", obj{"comment": strings.TrimSpace(s["text"]["v"].Value)}, nil)); err != nil {
		return map[string]string{"which": "O Teams não cancelou a reunião. Confira no Outlook."}
	}
	b.calendarChanged()
	return nil
}

func (b *Bridge) calendarChanged() {
	go func() {
		if err := b.readCalendar(b.ctx, time.Now()); err != nil {
			log.Printf("teams: %v", err)
		}
	}()
}

// addresses are people as an invitation has them. missing is one without an
// address.
func (b *Bridge) addresses(ctx context.Context, ids []string) (out []any, missing string) {
	out = []any{}
	for _, id := range ids {
		u, ok := b.person(id)
		if ok && u.Email == "" && strings.HasPrefix(u.MRI, "8:") {
			if got, err := b.remote.someProfiles(ctx, []string{u.MRI}); err == nil {
				u.Email = got[u.MRI].Email
			}
		}
		if u.Email == "" {
			return nil, cmp.Or(u.Name, "uma das pessoas")
		}
		if u.MRI == b.tenant.Self {
			continue
		}
		out = append(out, obj{"type": "required", "emailAddress": obj{"address": u.Email, "name": u.Name}})
	}
	return out, ""
}

func (s *formState) read(raw json.RawMessage) {
	var v struct {
		Values formState `json:"values"`
	}
	if err := json.Unmarshal(raw, &v); err == nil {
		*s = v.Values
	}
}
