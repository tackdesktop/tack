package teams

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/demo"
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
	return method == http.MethodPost && (path == "/v1.0/me/events" || path == "/v1.0/me/calendar/getSchedule" || calAnswer.MatchString(path)) || method == http.MethodPatch && calItem.MatchString(path)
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
	all := []any{button(calNew, tr("Nova reunião"))}
	if len(movable(now, es)) > 0 {
		all = append(all, button(calMove, tr("Mudar horário")), button(calDrop, tr("Cancelar reunião")))
	}
	return []any{obj{"type": "actions", "block_id": "calbuttons", "elements": all}}
}

func field(id, label string, needed bool, el obj) obj {
	el["action_id"] = "v"
	return obj{"type": "input", "block_id": id, "label": pt(label, 200), "optional": !needed, "element": el}
}

var lengths = []int{15, 30, 45, 60, 90, 120, 180, 240}

// whenFields ask for a day, a time and a length. turn is new each time at is
// (timeForm).
func whenFields(turn int, at time.Time, length int) []any {
	var opts []any
	var first obj
	offered := lengths
	if i, ok := slices.BinarySearch(lengths, length); !ok && length > 0 {
		offered = slices.Insert(slices.Clone(lengths), i, length)
	}
	for _, m := range offered {
		text := strconv.Itoa(m) + " min"
		if m > 60 && m%30 != 0 {
			text = strconv.Itoa(m/60) + " h " + strconv.Itoa(m%60) + " min"
		} else if m >= 60 {
			text = strings.TrimSuffix(strconv.FormatFloat(float64(m)/60, 'f', -1, 64), ".0") + " h"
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
		field(turned("day", turn), tr("Dia"), true, obj{"type": "datepicker", "initial_date": at.Format("2006-01-02")}),
		field(turned("time", turn), tr("Começa às"), true, obj{"type": "timepicker", "initial_time": at.Format("15:04")}),
		field("length", tr("Duração"), true, long)}
}

// nextHalfHour is where a new meeting starts unless told otherwise.
func nextHalfHour(now time.Time) time.Time {
	return now.Truncate(time.Minute).Add(time.Duration(30-now.Minute()%30) * time.Minute)
}

// meetingForm opens the form of one of the buttons. of is the meeting whose
// button it was, when it is one's; at and length are what to move it to, when
// that is known already (agenda.Source.Move).
func (b *Bridge) meetingForm(token, action, of string, at time.Time, length int) {
	now := time.Now()
	if action == calNew {
		b.newMeeting(token, nextHalfHour(now), 30)
		return
	}
	b.cal.mu.Lock()
	all := b.cal.events
	if d := b.cal.done; d != nil && !d.gone && d.event.ID != "" {
		if len(ofID(all, d.event.ID)) == 0 { // further away than the agenda goes
			all = append(slices.Clone(all), d.event)
		}
		if action == calMove && of == action && now.Sub(d.at) < doneFor { // likely the one just made
			of = d.event.ID
		}
	}
	if e, ok := b.cal.find(of); ok && len(ofID(all, of)) == 0 { // of another week
		all = append(slices.Clone(all), e)
	}
	mine := movable(now, all)
	b.cal.mu.Unlock()
	if len(mine) == 0 {
		return
	}
	var opts []any
	choose := obj{"type": "static_select", "placeholder": pt(tr("Escolha a reunião"), 150)}
	from := nextHalfHour(now)
	for i, e := range mine {
		o := obj{"text": pt(e.Start.at().In(now.Location()).Format(tr("02/01 15:04"))+"  "+titleOf(e), 75), "value": strconv.Itoa(i)}
		if opts = append(opts, o); e.ID == of {
			choose["initial_option"], from = o, e.Start.at().In(now.Location())
		}
	}
	if !at.IsZero() {
		from = at.In(now.Location())
	}
	choose["options"] = opts
	which := field("which", tr("Reunião"), true, choose)
	if action == calDrop {
		b.show(token, tr("Cancelar reunião"), tr("Cancelar reunião"), []any{which,
			field("text", tr("Mensagem para os convidados"), false, obj{"type": "plain_text_input", "multiline": true, "max_length": 1000})},
			openedForm{ch: calConv, back: "Voltar", send: func(s formState) map[string]string { return b.dropMeeting(s, mine) }})
		return
	}
	chosen := func(s formState) *calEvent {
		if i, ok := s.number("which"); ok && i >= 0 && i < len(mine) {
			return &mine[i]
		}
		return nil
	}
	f := &timeForm{title: tr("Mudar horário"), send: tr("Mudar"), at: from, blocks: func(turn int, at time.Time) []any {
		when := whenFields(turn, at, length)
		when[2].(obj)["optional"] = true
		when[2].(obj)["hint"] = pt("Vazia, continua a mesma.", 100)
		return append(append([]any{which}, when...), freeButton())
	}, with: func(ctx context.Context, s formState) ([]string, *calEvent, string) {
		e := chosen(s)
		if e == nil {
			return nil, nil, tr("Escolha a reunião primeiro.")
		}
		mails := []string{b.ownMail(ctx)}
		for _, g := range e.Guests {
			if a := g.Email.Address; a != "" && g.Type != "resource" && !slices.ContainsFunc(mails, func(m string) bool { return strings.EqualFold(m, a) }) {
				mails = append(mails, a)
			}
		}
		return mails, e, ""
	}, length: func(s formState) time.Duration {
		if n, ok := s.number("length"); ok && n > 0 {
			return time.Duration(n) * time.Minute
		}
		if e := chosen(s); e != nil {
			return e.End.at().Sub(e.Start.at())
		}
		return 0
	}}
	b.show(token, f.title, f.send, f.blocks(0, from), openedForm{ch: calConv, time: f, send: func(s formState) map[string]string { return b.moveMeeting(s, mine) }})
}

// planned is what the form of a new meeting starts with. A huddle's is made from
// a conversation, and always has its link.
type planned struct {
	huddle bool
	title  string
	guests []string
}

// newMeeting opens the form of a new meeting, at at for length minutes.
func (b *Bridge) newMeeting(token string, at time.Time, length int) {
	b.plan(token, at, length, planned{})
}

func (b *Bridge) plan(token string, at time.Time, length int, p planned) {
	length = slices.MinFunc(lengths, func(x, y int) int { return cmp.Compare(max(x-length, length-x), max(y-length, length-y)) })
	teams := obj{"text": pt(tr("Reunião do Teams, com link"), 75), "value": "on"}
	title := obj{"type": "plain_text_input", "max_length": 250}
	if p.title != "" {
		title["initial_value"] = pt(p.title, 250)["text"]
	}
	guests := obj{"type": "multi_users_select", "placeholder": pt(tr("Escolha as pessoas"), 150)}
	if who := b.invitable(p.guests); len(who) > 0 {
		guests["initial_users"] = who
	}
	head, send := tr("Nova reunião"), tr("Criar")
	if p.huddle {
		head, send = tr("Agendar huddle"), tr("Agendar")
	}
	f := &timeForm{title: head, send: send, at: at, blocks: func(turn int, at time.Time) []any {
		out := append(append([]any{field("title", tr("Título"), true, title), field("guests", tr("Convidados"), false, guests)}, whenFields(turn, at, length)...), freeButton())
		if !p.huddle {
			out = append(out, field("online", tr("Onde"), false, obj{"type": "checkboxes", "options": []any{teams}, "initial_options": []any{teams}}))
		}
		return append(out, field("text", tr("Descrição"), false, obj{"type": "plain_text_input", "multiline": true, "max_length": 3000}))
	}, with: func(ctx context.Context, s formState) ([]string, *calEvent, string) {
		guests, missing := b.addresses(ctx, s["guests"]["v"].Users)
		if missing != "" {
			return nil, nil, tr("O Teams não informou o e-mail de ") + escape(missing) + "."
		}
		if len(guests) == 0 {
			return nil, nil, tr("Escolha os convidados primeiro.")
		}
		mails := []string{b.ownMail(ctx)}
		for _, g := range guests {
			mails = append(mails, g.(obj)["emailAddress"].(obj)["address"].(string))
		}
		return mails, nil, ""
	}, length: func(s formState) time.Duration {
		n, _ := s.number("length")
		return time.Duration(n) * time.Minute
	}}
	b.show(token, f.title, f.send, f.blocks(0, f.at), openedForm{ch: calConv, send: func(s formState) map[string]string { return b.makeMeeting(s, p.huddle) }, time: f})
}

// invitable are those of users who have an address to be invited at: no app, and
// not the viewer.
func (b *Bridge) invitable(users []string) (out []string) {
	for _, id := range users {
		if u, ok := b.person(id); ok && id != demo.SelfID && strings.HasPrefix(u.MRI, "8:") && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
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
		return at, map[string]string{"day": tr("Escolha o dia.")}
	case err != nil:
		return at, map[string]string{"time": tr("Escolha a hora.")}
	case at.Before(time.Now().Add(-5 * time.Minute)):
		return at, map[string]string{"time": tr("Este horário já passou.")}
	}
	return at, nil
}

func calSpan(at time.Time, length time.Duration) obj {
	zone := localZone()
	return obj{"start": obj{"dateTime": at.Format(calWall), "timeZone": zone}, "end": obj{"dateTime": at.Add(length).Format(calWall), "timeZone": zone}}
}

func (b *Bridge) makeMeeting(s formState, huddle bool) map[string]string {
	title := strings.TrimSpace(s["title"]["v"].Value)
	if title == "" {
		return map[string]string{"title": tr("Dê um título.")}
	}
	at, wrong := s.start()
	if wrong != nil {
		return wrong
	}
	length, ok := s.number("length")
	if !ok || length <= 0 {
		return map[string]string{"length": tr("Escolha a duração.")}
	}
	ctx, cancel := b.writing()
	defer cancel()
	guests, missing := b.addresses(ctx, s["guests"]["v"].Users)
	if missing != "" {
		return map[string]string{"guests": tr("O Teams não informou o e-mail de ") + missing + "."}
	}
	body := calSpan(at, time.Duration(length)*time.Minute)
	body["subject"], body["attendees"] = title, guests
	online := huddle || len(s["online"]["v"].Many) > 0
	if body["isOnlineMeeting"] = online; online {
		body["onlineMeetingProvider"] = "teamsForBusiness"
	}
	if t := strings.TrimSpace(s["text"]["v"].Value); t != "" {
		body["body"] = obj{"contentType": "text", "content": t}
	}
	var made calEvent
	if err := logged(b.remote.do(ctx, "nova reunião", http.MethodPost, audGraph, events, body, &made)); err != nil {
		return map[string]string{"title": tr("O Teams não criou a reunião. Confira no Outlook antes de tentar de novo.")}
	}
	made.Subject, made.Mine = title, true
	made.put(at, time.Duration(length)*time.Minute)
	head := tr(":white_check_mark: *Reunião criada.*")
	if huddle {
		head = tr(":white_check_mark: *Huddle agendado.*")
	}
	b.did(calDone{head: head + told(guests), event: made})
	return nil
}

func (b *Bridge) moveMeeting(s formState, mine []calEvent) map[string]string {
	i, ok := s.number("which")
	if !ok || i < 0 || i >= len(mine) {
		return map[string]string{"which": tr("Escolha a reunião.")}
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
		return map[string]string{"which": tr("O Teams não mudou a reunião. Tente de novo.")}
	}
	e := mine[i]
	was := e.Start.at().In(time.Local).Format(tr("02/01 às 15:04"))
	e.put(at, length)
	b.did(calDone{head: tr(":white_check_mark: *Horário mudado.* Era ") + was + ".", event: e})
	return nil
}

// dropMeeting cancels a meeting; Outlook tells the guests.
func (b *Bridge) dropMeeting(s formState, mine []calEvent) map[string]string {
	i, ok := s.number("which")
	if !ok || i < 0 || i >= len(mine) {
		return map[string]string{"which": tr("Escolha a reunião.")}
	}
	ctx, cancel := b.writing()
	defer cancel()
	if err := logged(b.remote.do(ctx, "cancelamento de reunião", http.MethodPost, audGraph, events+"/"+url.PathEscape(mine[i].ID)+"/cancel", obj{"comment": strings.TrimSpace(s["text"]["v"].Value)}, nil)); err != nil {
		return map[string]string{"which": tr("O Teams não cancelou a reunião. Confira no Outlook.")}
	}
	b.did(calDone{head: tr(":white_check_mark: *Reunião cancelada:* ") + escape(titleOf(mine[i])) + ", " + mine[i].Start.at().In(time.Local).Format(tr("02/01 às 15:04")) + ".", event: mine[i], gone: true})
	return nil
}

// calDone is what the viewer just did to a meeting. The agenda shows it where
// they clicked, before Graph's list has it.
type calDone struct {
	head  string
	event calEvent
	gone  bool // cancelled
	at    time.Time
}

const doneFor = 15 * time.Minute

// told says that the guests were invited.
func told(guests []any) string {
	switch len(guests) {
	case 0:
		return ""
	case 1:
		return tr(" 1 pessoa foi convidada.")
	}
	return fmt.Sprintf(tr(" %d pessoas foram convidadas."), len(guests))
}

func (e *calEvent) put(at time.Time, length time.Duration) {
	e.Start.DateTime, e.End.DateTime = at.UTC().Format(calWall), at.Add(length).UTC().Format(calWall)
}

// did shows d at once and reads the calendar again.
func (b *Bridge) did(d calDone) {
	now := time.Now()
	d.at = now
	c := &b.cal
	c.mu.Lock()
	c.done = &d
	c.events = d.over(now, c.events, dayStart(now), dayStart(now).AddDate(0, 0, calDays))
	c.respan(now)
	c.mu.Unlock()
	b.redrawAgenda(now)
	b.tell(unmarked(d.head))
	b.calendarChanged()
}

// over is the calendar with d in it: Graph's list may be some seconds behind.
func (d *calDone) over(now time.Time, es []calEvent, from, to time.Time) []calEvent {
	if d == nil || d.event.ID == "" || now.Sub(d.at) > 2*time.Minute {
		return es
	}
	es = slices.DeleteFunc(slices.Clone(es), func(e calEvent) bool { return e.ID == d.event.ID })
	if !d.gone && d.event.Start.at().Before(to) && d.event.End.at().After(from) {
		es = append(es, d.event)
		slices.SortStableFunc(es, func(x, y calEvent) int { return cmp.Compare(x.Start.at().Unix(), y.Start.at().Unix()) })
	}
	return es
}

func (b *Bridge) doneBlocks(now time.Time, es []calEvent) []any {
	b.cal.mu.Lock()
	d := b.cal.done
	b.cal.mu.Unlock()
	if d == nil || now.Sub(d.at) > doneFor {
		return nil
	}
	out := []any{section(d.head)}
	if d.gone {
		return append(out, obj{"type": "divider"})
	}
	e := d.event
	if got := ofID(es, e.ID); len(got) > 0 {
		e = got[0]
	}
	from, to := e.Start.at().In(now.Location()), e.End.at().In(now.Location())
	line := section(d.head + "\n*" + escape(titleOf(e)) + "*, " + tr(weekdays[from.Weekday()]) + ", " + from.Format(tr("02/01, das 15:04")) + tr(" às ") + to.Format("15:04"))
	if from.Before(dayStart(now).AddDate(0, 0, 2)) { // its card is right below, in its day
		if safeURL(e.Link) {
			line["accessory"] = obj{"type": "button", "action_id": "tack_cal_open", "url": e.Link, "text": pt(tr("Abrir no Outlook"), 60)}
		}
		return []any{line, obj{"type": "divider"}}
	}
	card := b.eventBlock(e)
	card["block_id"] = "done" + card["block_id"].(string)
	var buttons []any
	if e.ID != "" {
		button := func(id, text string) obj {
			return obj{"type": "button", "action_id": id, "value": e.ID, "text": pt(text, 60)}
		}
		buttons = append(buttons, button(calMove, tr("Mudar horário")), button(calDrop, tr("Cancelar")))
	}
	if safeURL(e.Link) {
		buttons = append(buttons, obj{"type": "button", "action_id": "tack_cal_open", "url": e.Link, "text": pt(tr("Abrir no Outlook"), 60)})
	}
	if out = append(out, card); len(buttons) > 0 {
		out = append(out, obj{"type": "actions", "block_id": "donebuttons", "elements": buttons})
	}
	return append(out, obj{"type": "divider"})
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
			return nil, cmp.Or(u.Name, tr("uma das pessoas"))
		}
		if u.MRI == b.tenant.Self {
			continue
		}
		b.umu.Lock()
		if b.cal.byMail == nil {
			b.cal.byMail = map[string]string{}
		}
		b.cal.byMail[strings.ToLower(u.Email)] = id
		b.umu.Unlock()
		out = append(out, obj{"type": "required", "emailAddress": obj{"address": u.Email, "name": u.Name}})
	}
	return out, ""
}

func (s *formState) read(raw json.RawMessage) {
	var v struct {
		Values formState `json:"values"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return
	}
	*s = formState{}
	latest := map[string]int{}
	for id, in := range v.Values {
		id, turn, _ := strings.Cut(id, "~") // turned
		n, _ := strconv.Atoi(turn)
		if old, ok := latest[id]; !ok || n > old {
			latest[id], (*s)[id] = n, in
		}
	}
}
