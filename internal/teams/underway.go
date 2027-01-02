package teams

import (
	"cmp"
	"context"
	"encoding/json"
	"log"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/slack"
)

// A huddle other people are in, in a group or a channel. Teams keeps it among the
// conversation's properties while it lasts: where it is, which is what one enters it
// by, who began it and until when that holds if nobody renews it. The conversation's
// notes say when it began and that it ended.

const (
	liveState    = "awareness_conversationLiveState" // a channel's has ":" and the post's id after it
	huddleNoteIn = 12 * time.Hour                    // a note older than this is of a huddle that is over
	smartNotify  = "huddles_allow_smart_notif"       // Preferences: also notify you about New huddles
	newHuddle    = 3 * time.Minute                   // and one that began before this is no news
)

type underway struct {
	at, call, by      string // by is who began it, an MRI
	kind, message     string // groupCall, adHocMeeting…; a channel's post
	tenant, organizer string
	data              json.RawMessage
	until, since      time.Time
	unseen            bool // the window had it end as the viewer left
}

// meets is whether Teams takes it for a meeting, which one enters with its settings.
func (u underway) meets() bool { return strings.HasSuffix(u.kind, "Meeting") }

// rawUnderway is that property, or the same in the list of conversations.
type rawUnderway struct {
	At        string          `json:"conversationUrl"`
	Call      string          `json:"conversationId"`
	By        string          `json:"groupCallInitiator"`
	Until     json.RawMessage `json:"expiration"`
	Status    string          `json:"status"`
	Kind      string          `json:"conversationType"`
	Message   string          `json:"messageId"`
	Tenant    string          `json:"tenantId"`
	Organizer string          `json:"organizerId"`
	Info      struct {
		Tenant    string `json:"tenantId"`
		Organizer string `json:"organizerId"`
	} `json:"meetingInfo"`
	Data json.RawMessage `json:"meetingData"`
}

// read is r when it goes on still.
func (r rawUnderway) read(now time.Time) (underway, bool) {
	u := underway{at: r.At, call: r.Call, by: r.By, kind: r.Kind, message: r.Message, data: r.Data,
		tenant: cmp.Or(r.Info.Tenant, r.Tenant), organizer: cmp.Or(r.Info.Organizer, r.Organizer)}
	s := strings.Trim(string(r.Until), `"`)
	if at, err := time.Parse(time.RFC3339, s); err == nil {
		u.until = at
	} else if n, err := strconv.ParseFloat(s, 64); err == nil && n > 1e12 {
		u.until = time.UnixMilli(int64(n))
	} else if err == nil {
		u.until = time.Unix(int64(n), 0)
	}
	if !allowedCall("POST", callRoute(u.at)) {
		u.at = "" // it is there, and is entered on Teams web
	}
	return u, u.call != "" && u.by != "" && u.until.After(now)
}

// underwayIn is the huddle among a conversation's properties.
func underwayIn(props map[string]json.RawMessage, now time.Time) (found *underway) {
	for k, v := range props {
		post, ok := strings.CutPrefix(k, liveState)
		if !ok {
			continue
		}
		var r rawUnderway
		inner(v, &r)
		r.Message = cmp.Or(strings.TrimPrefix(post, ":"), r.Message)
		if u, on := r.read(now); on && (found == nil || u.until.After(found.until)) {
			found = &u
		}
	}
	return found
}

// underways are the huddles going on, by conversation here.
type underways struct {
	mu    sync.Mutex
	of    map[string]underway
	notes map[string]huddleNote // the newest of one that began
	asked map[string]bool       // conversations being looked at; true is once more
	was   map[string]bool       // calls the viewer was in
	ends  map[string]*time.Timer
}

// huddleNote is what Teams wrote as a huddle began.
type huddleNote struct {
	ts, root, by string
	at           time.Time
}

// underway is the huddle going on in ch.
func (b *Bridge) underway(ch string) (underway, bool) {
	s := &b.underways
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.of[ch]
	return u, ok && u.until.After(time.Now())
}

// lookForHuddle asks Teams whether there is a huddle in conv.
func (b *Bridge) lookForHuddle(conv string) {
	conv, _, _ = strings.Cut(conv, ";")
	s := &b.underways
	if b.remote == nil || b.ctx == nil || !isGroup(conv) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, on := s.asked[conv]; on {
		s.asked[conv] = true
		return
	}
	if s.asked == nil {
		s.asked = map[string]bool{}
	}
	s.asked[conv] = false
	go func() {
		for again := true; again && b.ctx.Err() == nil; {
			time.Sleep(200 * time.Millisecond) // what is said of it comes together
			b.readUnderway(conv)
			s.mu.Lock()
			if again = s.asked[conv]; again {
				s.asked[conv] = false
			} else {
				delete(s.asked, conv)
			}
			s.mu.Unlock()
		}
	}()
}

func (b *Bridge) readUnderway(conv string) {
	ch, ok := b.idOf(conv)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(b.ctx, 15*time.Second)
	defer cancel()
	var c struct {
		Properties map[string]json.RawMessage `json:"threadProperties"`
	}
	if err := b.remote.do(ctx, "huddle em andamento", "GET", audIC3, b.remote.conversation(conv, "")+"?view=msnp24Equivalent", nil, &c); err != nil {
		log.Printf("teams: %v", err)
		if _, on := b.underway(ch); on {
			return // for as long as it was said to
		}
	}
	b.huddleIs(ch, underwayIn(c.Properties, time.Now()), true)
}

// huddlesAre takes the ones there are as the app starts.
func (b *Bridge) huddlesAre(all map[string]underway) {
	for conv, u := range all {
		if ch, ok := b.idOf(conv); ok {
			b.huddleIs(ch, &u, false)
		}
	}
}

// huddleIs takes that u is the huddle of ch now, nil for none. news is false for what
// was there when the app started.
func (b *Bridge) huddleIs(ch string, u *underway, news bool) {
	s := &b.underways
	s.mu.Lock()
	was, had := s.of[ch]
	if u == nil {
		delete(s.of, ch)
	} else {
		if s.of == nil {
			s.of = map[string]underway{}
		}
		note := s.notes[ch]
		switch {
		case had && was.call == u.call:
			u.since = was.since
		case time.Since(note.at) < huddleNoteIn:
			u.since = note.at
		default:
			u.since = time.Now()
		}
		s.of[ch] = *u
	}
	if s.ends == nil {
		s.ends = map[string]*time.Timer{}
	}
	if t := s.ends[ch]; t != nil {
		t.Stop()
		delete(s.ends, ch)
	}
	if u != nil && b.ctx != nil { // Teams renews it, or else it is over
		conv := b.teamsConv(ch)
		s.ends[ch] = time.AfterFunc(time.Until(u.until)+5*time.Second, func() { b.lookForHuddle(conv) })
	}
	same := had && u != nil && was.call == u.call && !was.unseen
	been := u != nil && s.was[u.call]
	s.mu.Unlock()
	if same || !had && u == nil {
		return
	}
	if u != nil {
		log.Printf("teams: há um huddle numa conversa (%s, %s, até %s, com endereço: %v)", ch[:1], cmp.Or(u.kind, "sem tipo"), u.until.Format("15:04"), u.at != "")
	} else {
		log.Printf("teams: o huddle de uma conversa acabou (%s)", ch[:1])
		u, was.until = &was, time.Time{}
	}
	b.showUnderway(ch, *u)
	if news && !been {
		b.tellUnderway(ch, *u)
	}
}

// over is whether it ended, for what shows it.
func (u underway) over() bool { return u.until.IsZero() }

// roomIn is u as Slack has it. Teams says who began it, and not who is there.
func (b *Bridge) roomIn(ch string, u underway) obj {
	by := b.userID(u.by)
	room := roomOf(ch, u.since)
	room["created_by"], room["participants"], room["participant_history"], room["call_family"] = by, []string{by}, []string{by}, "huddle"
	if u.over() {
		room["participants"], room["has_ended"], room["date_end"] = []string{}, true, time.Now().Unix()
	}
	return room
}

// showUnderway has the window show that there is a huddle in ch, or that it is over.
func (b *Bridge) showUnderway(ch string, u underway) {
	b.introduce([]string{u.by})
	room, w := b.roomIn(ch, u), b.sess.World
	if u.over() {
		w.Underway(ch, nil)
	} else {
		w.Underway(ch, room)
	}
	if !b.lineIn(ch) { // else the line says who is in it
		kind := "sh_room_join"
		if u.over() {
			kind = "sh_room_leave"
		}
		w.Push(map[string]any{"type": kind, "user": b.userID(u.by), "room": room, "huddle": room})
	}
	s := &b.underways
	s.mu.Lock()
	note := s.notes[ch]
	s.mu.Unlock()
	if note.ts != "" && w.Has(ch, note.ts) {
		m := huddleMessage(note.ts, room)
		m.ThreadTS = note.root
		w.Place(ch, m)
	}
}

// lineIn is whether the viewer is in ch's huddle, or on their way into it.
func (b *Bridge) lineIn(ch string) bool {
	b.lines.mu.Lock()
	defer b.lines.mu.Unlock()
	for _, l := range b.lines.on {
		if l.ch == ch {
			return true
		}
	}
	return false
}

// noteBegan takes the note of a huddle that began, and has the window show the huddle
// in its place while it goes on.
func (b *Bridge) noteBegan(out *slack.Message, m Message) bool {
	ch, root := convSlack(b, m), ""
	if r := rootOf(m); r != "" {
		root, _ = slackTS(r)
	}
	ms, _ := strconv.ParseInt(m.ID, 10, 64)
	if ch == "" || strings.HasPrefix(ch, "D") {
		return false
	}
	s := &b.underways
	note := huddleNote{ts: out.TS, root: root, by: mriOf(m.From), at: time.UnixMilli(ms)}
	s.mu.Lock()
	newest := !note.at.Before(s.notes[ch].at)
	fresh := note.at.After(s.notes[ch].at)
	if s.notes == nil {
		s.notes = map[string]huddleNote{}
	}
	if newest {
		s.notes[ch] = note
	}
	s.mu.Unlock()
	if fresh && time.Since(note.at) < huddleNoteIn {
		b.lookForHuddle(convIn(m.ConversationLink))
	}
	u, on := b.underway(ch)
	if !newest || !on {
		return false
	}
	*out = huddleMessage(out.TS, b.roomIn(ch, u))
	return true
}

// noteEnded takes the note of one that ended: Teams takes a while to say so of the
// conversation.
func (b *Bridge) noteEnded(m Message) {
	ch := convSlack(b, m)
	ms, _ := strconv.ParseInt(m.ID, 10, 64)
	if u, on := b.underway(ch); on && time.UnixMilli(ms).After(u.since) {
		go b.huddleIs(ch, nil, true)
	}
}

// left is after the viewer's own line in ch: the others may have stayed.
func (b *Bridge) left(ch string) {
	s := &b.underways
	s.mu.Lock()
	if u, on := s.of[ch]; on {
		if s.was == nil {
			s.was = map[string]bool{}
		}
		s.was[u.call], u.unseen = true, true
		s.of[ch] = u
	}
	s.mu.Unlock()
	b.sess.World.Underway(ch, nil)
	b.lookForHuddle(b.teamsConv(ch))
}

// tellUnderway has the viewer told of a huddle that begins in a channel, which rings
// nobody. In a group Teams rings, and one that was planned has its reminder.
func (b *Bridge) tellUnderway(ch string, u underway) {
	w := b.sess.World
	if _, _, channel := b.channel(ch); !channel || u.over() || u.by == b.tenant.Self || u.kind == "scheduledMeeting" || time.Since(u.since) > newHuddle || b.hiddenChannel(ch) {
		return
	}
	if on, set := w.Pref(smartNotify).(bool); set && !on {
		return
	}
	w.Push(map[string]any{"type": "huddle_recommend", "channel_id": ch, "talking_users": []string{b.userID(u.by)}})
}

// link is where u opens on Teams web, "" when nothing says it.
func (u underway) link(conv string) string {
	if !u.meets() || u.tenant == "" || u.organizer == "" {
		return ""
	}
	at, _ := json.Marshal(obj{"Tid": u.tenant, "Oid": u.organizer})
	return "https://teams.microsoft.com/l/meetup-join/" + url.PathEscape(conv) + "/" + cmp.Or(u.message, "0") + "?context=" + url.QueryEscape(string(at))
}

// enter has l go into u instead of calling the people of the conversation.
func (l *line) enter(u underway) {
	conv, _ := l.b.convOf(l.ch)
	l.into = u.at
	if l.meet == nil && u.meets() {
		l.meet = &meetingAt{thread: conv, message: cmp.Or(u.message, "0"), tenant: u.tenant, organizer: u.organizer}
	}
}

func errHuddleOver() error {
	return &huddle.CallError{Title: tr("O huddle não foi completado"), Text: tr("Este huddle já terminou.")}
}
