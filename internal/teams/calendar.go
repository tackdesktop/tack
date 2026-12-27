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
	"strings"
	"sync"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/slack"
)

// The calendar is an app of the workspace, as Outlook's is in Slack: a
// conversation that exists only here, with today's and tomorrow's meetings,
// the button to join and the answer to the invitation, and a message before
// each meeting starts.

const (
	calUser      = "U0TACKCALEN"
	calConv      = "D0TACKCALEN"
	calEvery     = 10 * time.Minute
	calLate      = 5 * time.Minute // a reminder later than this is no use
	calDays      = 8               // how far the agenda goes
	calMost      = 20              // meetings a day in the message
	calendarView = graph + "/me/calendarView?"
)

var calAnswer = regexp.MustCompile(`^/v1\.0/me/events/[^/]+/(accept|tentativelyAccept|decline|cancel)$`)

// calTime is a time as Graph writes it: UTC, unless asked otherwise.
type calTime struct {
	DateTime string `json:"dateTime"`
}

func (t calTime) at() time.Time {
	v, _ := time.Parse("2006-01-02T15:04:05.9999999", t.DateTime)
	return v
}

type calPerson struct {
	Email struct {
		Address string `json:"address"`
		Name    string `json:"name"`
	} `json:"emailAddress"`
}

type calGuest struct {
	calPerson
	Type   string `json:"type"`
	Status struct {
		Response string `json:"response"`
	} `json:"status"`
}

type calEvent struct {
	ID        string     `json:"id"`
	Subject   string     `json:"subject"`
	Start     calTime    `json:"start"`
	End       calTime    `json:"end"`
	AllDay    bool       `json:"isAllDay"`
	Cancelled bool       `json:"isCancelled"`
	Mine      bool       `json:"isOrganizer"`
	Reminds   bool       `json:"isReminderOn"`
	Before    int        `json:"reminderMinutesBeforeStart"`
	Organizer calPerson  `json:"organizer"`
	Guests    []calGuest `json:"attendees"`
	Meeting   struct {
		Join string `json:"joinUrl"`
	} `json:"onlineMeeting"`
	Location struct {
		Name string `json:"displayName"`
	} `json:"location"`
	Response struct {
		Response string `json:"response"`
	} `json:"responseStatus"`
	Link string `json:"webLink"`
}

const calFields = "id,subject,start,end,isAllDay,isCancelled,isOrganizer,isReminderOn,reminderMinutesBeforeStart,organizer,attendees,onlineMeeting,location,responseStatus,webLink"

type calendar struct {
	panel  sync.Mutex // the day being drawn; taken before mu
	mu     sync.Mutex
	events []calEvent
	told   map[string]bool   // reminders given, by event and start
	posts  map[string]string // message ts -> the event it is about; "" the agenda
	agenda string            // its ts
	shown  string            // its blocks as last drawn
	byMail map[string]string // address -> member; under Bridge.umu
	done   *calDone          // what the viewer just did, shown under the buttons
}

func (b *Bridge) calendarPeople() (slack.User, slack.Conversation) {
	u := slack.User{ID: calUser, TeamID: demo.TeamID, Name: "calendario", RealName: tr("Calendário"), IsBot: true, Presence: "active", Updated: time.Now().Unix(),
		Profile: slack.Profile{RealName: tr("Calendário"), DisplayName: tr("Calendário"), FirstName: tr("Calendário"), Title: tr("Suas reuniões. Só você vê esta conversa"), APIAppID: "A0TACKCALEN", BotID: "B0TACKCALEN", Team: demo.TeamID, Fields: json.RawMessage(`{}`)}}
	b.setAvatar(&u)
	return u, slack.Conversation{ID: calConv, IsIM: true, User: calUser, IsOpen: true, ContextTeamID: demo.TeamID, Created: time.Now().Unix()}
}

// apps are the conversations that aren't Teams'.
func (b *Bridge) apps() []string {
	if b.remote == nil {
		return nil
	}
	out := []string{calConv}
	b.records.mu.Lock()
	if b.records.shown {
		out = append(out, callsConv)
	}
	b.records.mu.Unlock()
	if b.agentHere.Load() {
		out = append(out, agentConv)
	}
	return out
}

func (r *Remote) calendar(ctx context.Context, from, to time.Time) ([]calEvent, error) {
	const f = "2006-01-02T15:04:05Z"
	q := url.Values{"startDateTime": {from.UTC().Format(f)}, "endDateTime": {to.UTC().Format(f)}, "$select": {calFields}, "$orderby": {"start/dateTime"}, "$top": {"100"}}
	var out struct {
		Value []calEvent `json:"value"`
	}
	err := r.do(ctx, "calendário", http.MethodGet, audGraph, calendarView+q.Encode(), nil, &out)
	return out.Value, err
}

// Calendar keeps the calendar's conversation up to date until ctx ends.
func (b *Bridge) Calendar(ctx context.Context) {
	tick := time.NewTicker(20 * time.Second)
	defer tick.Stop()
	var readAt time.Time
	day, failed, refused := -1, 0, false
	for {
		now := time.Now()
		if now.Sub(readAt) > calEvery*time.Duration(1+min(failed, 5)) || now.YearDay() != day && failed == 0 {
			readAt, day = now, now.YearDay()
			if err := b.readCalendar(ctx, now); err != nil {
				if ctx.Err() != nil {
					return
				}
				failed++
				log.Printf("teams: %v", err)
				if isStatus(err, 401) || isStatus(err, 403) {
					if !refused {
						b.quietly(now, []any{section(tr("O Teams não liberou o calendário desta conta para o Tack."))})
					}
					refused, readAt = true, now.Add(time.Hour) // it may be let in later
				}
			} else {
				failed, refused = 0, false
			}
		}
		b.remind(now)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func dayStart(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

func (b *Bridge) readCalendar(ctx context.Context, now time.Time) error {
	today := dayStart(now)
	events, err := b.remote.calendar(ctx, today, today.AddDate(0, 0, calDays))
	if err != nil {
		return err
	}
	for i := range events {
		if e := &events[i]; e.AllDay { // a date, not a moment: midnight here
			for _, t := range []*calTime{&e.Start, &e.End} {
				v := t.at()
				t.DateTime = time.Date(v.Year(), v.Month(), v.Day(), 0, 0, 0, 0, now.Location()).UTC().Format("2006-01-02T15:04:05")
			}
			if !e.End.at().After(e.Start.at()) {
				e.End.DateTime = e.Start.at().AddDate(0, 0, 1).Format("2006-01-02T15:04:05")
			}
		}
	}
	slices.SortStableFunc(events, func(x, y calEvent) int { return cmp.Compare(x.Start.at().Unix(), y.Start.at().Unix()) })
	near := slices.IndexFunc(events, func(e calEvent) bool { return !e.Start.at().Before(today.AddDate(0, 0, 2)) })
	if near < 0 {
		near = len(events)
	}
	b.meetGuests(ctx, events[:near]) // the others show no guests
	c := &b.cal
	c.mu.Lock()
	old := c.events
	events = c.done.over(now, events)
	c.events = events
	var again []string
	for ts, id := range c.posts {
		if id != "" && !slices.EqualFunc(ofID(old, id), ofID(events, id), sameEvent) {
			again = append(again, ts)
		}
	}
	c.mu.Unlock()
	b.redrawAgenda(now)
	for _, ts := range again {
		b.redraw(ts)
	}
	return nil
}

func ofID(events []calEvent, id string) []calEvent {
	if i := slices.IndexFunc(events, func(e calEvent) bool { return e.ID == id }); i >= 0 {
		return events[i : i+1]
	}
	return nil
}

func sameEvent(x, y calEvent) bool {
	a, _ := json.Marshal(x)
	b, _ := json.Marshal(y)
	return string(a) == string(b)
}

func section(text string) obj {
	return obj{"type": "section", "text": obj{"type": "mrkdwn", "text": text}}
}

var (
	weekdays = [...]string{"domingo", "segunda", "terça", "quarta", "quinta", "sexta", "sábado"}
	months   = [...]string{"", "janeiro", "fevereiro", "março", "abril", "maio", "junho", "julho", "agosto", "setembro", "outubro", "novembro", "dezembro"}
)

func (b *Bridge) agendaBlocks(now time.Time, events []calEvent) []any {
	out := append(b.meetingButtons(now, events), b.doneBlocks(now, events)...)
	for i, name := range []string{tr("Hoje"), tr("Amanhã")} {
		from := dayStart(now).AddDate(0, 0, i)
		to := from.AddDate(0, 0, 1)
		head := fmt.Sprintf(tr("*%s, %s, %d de %s*"), name, tr(weekdays[from.Weekday()]), from.Day(), tr(months[from.Month()]))
		var whole []string
		var cards []any
		more := 0
		for _, e := range events {
			s, end := e.Start.at(), e.End.at()
			if !s.Before(to) || !end.After(from) || e.Cancelled || e.Response.Response == "declined" {
				continue
			}
			switch {
			case e.AllDay:
				whole = append(whole, "• "+escape(titleOf(e))+tr(" (dia inteiro)"))
			case len(cards) == calMost:
				more++
			default:
				cards = append(cards, b.eventBlock(e))
			}
		}
		if len(cards) == 0 && len(whole) == 0 {
			head += tr("\nNenhuma reunião.")
		}
		if len(whole) > 0 {
			head += "\n" + strings.Join(whole, "\n")
		}
		out = append(append(out, section(head)), cards...)
		if more > 0 {
			out = append(out, section(fmt.Sprintf("E mais %d.", more)))
		}
	}
	return append(out, nextDays(now, events)...)
}

// nextDays are the meetings after tomorrow, a line each.
func nextDays(now time.Time, events []calEvent) []any {
	var lines []string
	last, n := "", 0
	for _, e := range events {
		at := e.Start.at().In(now.Location())
		if at.Before(dayStart(now).AddDate(0, 0, 2)) || e.Cancelled || e.Response.Response == "declined" {
			continue
		}
		if n++; n > 30 {
			continue
		}
		if day := fmt.Sprintf(tr("*%s, %d de %s*"), tr(weekdays[at.Weekday()]), at.Day(), tr(months[at.Month()])); day != last {
			last = day
			lines = append(lines, day)
		}
		when := at.Format("15:04") + "–" + e.End.at().In(now.Location()).Format("15:04")
		if e.AllDay {
			when = tr("dia inteiro")
		}
		title := escape(clip(titleOf(e), 80))
		if e.Link != "" {
			title = "<" + e.Link + "|" + strings.ReplaceAll(title, "|", "¦") + ">"
		}
		lines = append(lines, "• "+when+"  "+title)
	}
	if n > 30 {
		lines = append(lines, fmt.Sprintf("E mais %d.", n-30))
	}
	out := []any{}
	for i := 0; i < len(lines); { // Slack's limit for a text is 3000
		size, from := 0, i
		for ; i < len(lines) && size+len(lines[i]) < 2900; i++ {
			size += len(lines[i]) + 1
		}
		if i == from {
			i++ // an address too long to show
			continue
		}
		out = append(out, section(strings.Join(lines[from:i], "\n")))
	}
	if len(out) > 0 {
		out = append([]any{obj{"type": "divider"}, section(tr("*Próximos dias*"))}, out...)
	}
	return out
}

func titleOf(e calEvent) string {
	return cmp.Or(strings.TrimSpace(e.Subject), tr("(Sem título)"))
}

// rsvps are Graph's answers as the card has them.
var rsvps = map[string]string{"accepted": "accepted", "organizer": "accepted", "declined": "declined", "tentativelyaccepted": "tentative"}

func (b *Bridge) eventBlock(e calEvent) obj {
	guests := []any{}
	count := 0
	mine := false
	for _, g := range e.Guests {
		if strings.EqualFold(g.Type, "resource") { // a room
			continue
		}
		count++
		rsvp := cmp.Or(rsvps[strings.ToLower(g.Status.Response)], "needs_action")
		id := ""
		if !mine && b.isSelf(g.calPerson) {
			// the list lags behind the viewer's own answer
			id, mine, rsvp = demo.SelfID, true, cmp.Or(rsvps[strings.ToLower(e.Response.Response)], rsvp)
		} else {
			id = b.guest(g.calPerson)
		}
		guests = append(guests, obj{"user_id": id, "rsvp": rsvp})
	}
	if !mine && !e.Mine && count > 0 { // invited through a group
		count++
		guests = append(guests, obj{"user_id": demo.SelfID, "rsvp": cmp.Or(rsvps[strings.ToLower(e.Response.Response)], "needs_action")})
	}
	organizer := demo.SelfID
	if !e.Mine {
		organizer = b.guest(e.Organizer)
	}
	join, provider := e.Meeting.Join, "msft_teams"
	if join == "" {
		join, provider = e.Location.Name, ""
		if u, err := url.Parse(join); err != nil || u.Scheme != "https" || u.Host == "" {
			join = ""
		}
	}
	status := "confirmed"
	if e.Cancelled {
		status = "cancelled"
	}
	return obj{"type": "event", "block_id": slackID("ev", e.ID), "event_id": e.ID, "event": obj{
		"title": titleOf(e), "start": obj{"date_time": e.Start.at().Unix()}, "end": obj{"date_time": e.End.at().Unix()},
		"organizer": obj{"user_id": organizer}, "attendees": guests, "attendee_count": count, "app_type": "ocal",
		"meeting_provider": provider, "meeting_url": join, "web_link": e.Link, "status": status, "copies": []any{}}}
}

// isSelf reports whether p is the viewer. The address they sign in with may
// not be the one their mail has.
func (b *Bridge) isSelf(p calPerson) bool {
	b.umu.RLock()
	defer b.umu.RUnlock()
	return b.isSelfLocked(p)
}

func (b *Bridge) isSelfLocked(p calPerson) bool {
	u := b.users[demo.SelfID]
	for _, a := range []string{u.Email, b.remote.me.Email} {
		if a != "" && strings.EqualFold(a, p.Email.Address) {
			return true
		}
	}
	_, mine, _ := strings.Cut(b.remote.me.Email, "@")
	_, theirs, _ := strings.Cut(p.Email.Address, "@")
	return u.Name != "" && u.Name == p.Email.Name && strings.EqualFold(mine, theirs)
}

// meetGuests finds who the invited are among the organization's people. One
// address at a time names each answer; they are few, and asked once.
func (b *Bridge) meetGuests(ctx context.Context, events []calEvent) {
	var ask []string
	seen := map[string]bool{}
	b.umu.RLock()
	for _, e := range events {
		for _, p := range append([]calPerson{e.Organizer}, people(e.Guests)...) {
			addr := strings.ToLower(p.Email.Address)
			if addr != "" && !seen[addr] && b.cal.byMail[addr] == "" && !b.isSelfLocked(p) {
				seen[addr] = true
				ask = append(ask, addr)
			}
		}
	}
	b.umu.RUnlock()
	ask = ask[:min(len(ask), 60)]
	found := make([]User, len(ask))
	var wg sync.WaitGroup
	slot := make(chan struct{}, 6)
	for i, addr := range ask {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slot <- struct{}{}
			defer func() { <-slot }()
			got, err := b.remote.profilesBy(ctx, []string{addr}, true)
			if err != nil {
				return
			}
			for _, u := range got {
				if strings.HasPrefix(u.MRI, "8:") && u.Name != "" {
					found[i] = u
				}
			}
		}()
	}
	wg.Wait()
	for i, u := range found {
		if u.MRI == "" {
			continue
		}
		id := b.userID(u.MRI)
		b.umu.Lock()
		_, known := b.users[id]
		if !known {
			b.users[id] = u
		}
		if b.cal.byMail == nil {
			b.cal.byMail = map[string]string{}
		}
		b.cal.byMail[ask[i]] = id
		b.umu.Unlock()
		if !known {
			b.sess.World.PutUser(b.user(u))
		}
	}
}

func people(gs []calGuest) (out []calPerson) {
	for _, g := range gs {
		if !strings.EqualFold(g.Type, "resource") {
			out = append(out, g.calPerson)
		}
	}
	return out
}

// guest is the member with p's address, or one made for somebody from
// outside.
func (b *Bridge) guest(p calPerson) string {
	addr := strings.ToLower(p.Email.Address)
	b.umu.RLock()
	id := b.cal.byMail[addr]
	if id == "" && addr != "" {
		for i, u := range b.users {
			if strings.EqualFold(u.Email, addr) {
				id = i
				break
			}
		}
	}
	b.umu.RUnlock()
	if id == "" {
		u := User{Name: cmp.Or(p.Email.Name, p.Email.Address, "Convidado"), Email: p.Email.Address}
		su := b.user(u)
		su.ID = slackID("U", "mail:"+addr+"|"+u.Name)
		b.setAvatar(&su)
		b.sess.World.PutUser(su)
		b.umu.Lock()
		b.users[su.ID] = u
		b.umu.Unlock()
		id = su.ID
	}
	if addr != "" {
		b.umu.Lock()
		if b.cal.byMail == nil {
			b.cal.byMail = map[string]string{}
		}
		b.cal.byMail[addr] = id
		b.umu.Unlock()
	}
	return id
}

// agendaTS is the agenda's place in its conversation: the day's first message.
func agendaTS(now time.Time) string { return fmt.Sprintf("%d.000100", dayStart(now).Unix()+1) }

// waiting is the agenda until the calendar is read. Without a message the
// client leaves an app's conversation out of the sidebar.
func waiting(now time.Time) slack.Message {
	raw, _ := json.Marshal([]any{section("Lendo a sua agenda…")})
	return agendaMessage(now, raw)
}

// agendaMessage is the agenda, which no notification announces.
func agendaMessage(now time.Time, blocks json.RawMessage) slack.Message {
	m := calMessage(agendaTS(now), "Sua agenda", blocks)
	m.NoNotifications = true
	return m
}

// redrawAgenda shows the day as it is known now. One at a time: a slower
// reader would put back what it saw before a meeting was made or cancelled.
func (b *Bridge) redrawAgenda(now time.Time) {
	c := &b.cal
	c.panel.Lock()
	defer c.panel.Unlock()
	c.mu.Lock()
	es := c.events
	c.mu.Unlock()
	b.quietly(now, b.agendaBlocks(now, es))
}

// quietly shows the agenda without a notification: one message a day,
// changed when the day does.
func (b *Bridge) quietly(now time.Time, blocks []any) {
	raw, _ := json.Marshal(blocks)
	ts := agendaTS(now)
	c := &b.cal
	c.mu.Lock()
	first, same := c.agenda != ts, c.shown == string(raw)
	c.agenda, c.shown = ts, string(raw)
	c.mu.Unlock()
	w := b.sess.World
	switch {
	case first:
		w.MarkRead(calConv, ts) // it tells nobody: a new day isn't news
		w.Sync(calConv, agendaMessage(now, raw))
	case !same:
		w.Change(calConv, ts, func(m *slack.Message) { m.Blocks = raw })
	}
}

func calMessage(ts, text string, blocks json.RawMessage) slack.Message {
	return slack.Message{Type: "message", TS: ts, User: calUser, BotID: "B0TACKCALEN", AppID: "A0TACKCALEN", Text: text, Blocks: blocks}
}

// remind says which meetings are about to start.
func (b *Bridge) remind(now time.Time) {
	c := &b.cal
	before := b.Reminder()
	if before == 0 {
		return
	}
	c.mu.Lock()
	var due []calEvent
	for _, e := range c.events {
		s := e.Start.at()
		key := e.ID + "|" + e.Start.DateTime
		early := e.Before
		if before > 0 {
			early = before
		}
		if e.AllDay || e.Cancelled || !e.Reminds && before < 0 || e.Response.Response == "declined" || c.told[key] ||
			now.Before(s.Add(-time.Duration(early)*time.Minute)) || now.After(s.Add(calLate)) {
			continue
		}
		if c.told == nil {
			c.told = map[string]bool{}
		}
		c.told[key] = true
		due = append(due, e)
	}
	c.mu.Unlock()
	for _, e := range due {
		raw, _ := json.Marshal([]any{b.eventBlock(e)})
		ts, err := slackTS(fmt.Sprint(time.Now().UnixMilli()))
		if err != nil {
			continue
		}
		ts = b.sess.World.Receive(calConv, calMessage(ts, escape(titleOf(e))+" "+startsIn(e.Start.at().Sub(now)), raw))
		c.mu.Lock()
		if c.posts == nil {
			c.posts = map[string]string{}
		}
		c.posts[ts] = e.ID
		c.mu.Unlock()
	}
}

func startsIn(d time.Duration) string {
	m := int((d + 30*time.Second) / time.Minute)
	switch {
	case d <= 0 || m == 0:
		return tr("começou agora")
	case m == 1:
		return tr("começa em 1 minuto")
	case m < 60:
		return fmt.Sprintf(tr("começa em %d minutos"), m)
	case m%60 == 0 && m < 24*60:
		return fmt.Sprintf(tr("começa em %d h"), m/60)
	case m < 24*60:
		return fmt.Sprintf(tr("começa em %d h %d min"), m/60, m%60)
	}
	return tr("é daqui a mais de um dia")
}

// redraw draws the message about one meeting again; it says so when the
// meeting is gone.
func (b *Bridge) redraw(ts string) {
	c := &b.cal
	c.mu.Lock()
	e := ofID(c.events, c.posts[ts])
	c.mu.Unlock()
	blocks := []any{section(tr("Esta reunião não está mais no seu calendário."))}
	if len(e) > 0 {
		blocks = []any{b.eventBlock(e[0])}
	}
	raw, _ := json.Marshal(blocks)
	b.sess.World.Change(calConv, ts, func(m *slack.Message) { m.Blocks = raw })
}

// Answer answers a meeting's invitation; the organizer is told, as from
// Outlook.
func (b *Bridge) Answer(id, rsvp string) error {
	verb := map[string]string{"accepted": "accept", "declined": "decline", "tentative": "tentativelyAccept"}[rsvp]
	c := &b.cal
	c.mu.Lock()
	known := len(ofID(c.events, id)) > 0
	c.mu.Unlock()
	if verb == "" || !known {
		return logged(errNotHere)
	}
	ctx, cancel := b.writing()
	defer cancel()
	if err := logged(b.remote.do(ctx, "resposta ao convite", http.MethodPost, audGraph, graph+"/me/events/"+url.PathEscape(id)+"/"+verb, obj{"sendResponse": true}, nil)); err != nil {
		return err
	}
	c.mu.Lock()
	c.events = slices.Clone(c.events)
	if e := ofID(c.events, id); len(e) > 0 {
		e[0].Response.Response = map[string]string{"accept": "accepted", "decline": "declined", "tentativelyAccept": "tentativelyAccepted"}[verb]
	}
	var posts []string
	for ts, of := range c.posts {
		if of == id {
			posts = append(posts, ts)
		}
	}
	c.mu.Unlock()
	b.redrawAgenda(time.Now())
	for _, ts := range posts {
		b.redraw(ts)
	}
	return nil
}
