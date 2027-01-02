package teams

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"net/http"
	"net/url"
	"slices"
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
	note              huddleNote // where the conversation has it
	unseen            bool       // the window had it end as the viewer left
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

// underwayIn are the huddles among a conversation's properties, the one that holds for
// longest first: a channel may have one in each of its posts.
func underwayIn(props map[string]json.RawMessage, now time.Time) (all []underway) {
	for k, v := range props {
		post, ok := strings.CutPrefix(k, liveState)
		if !ok {
			continue
		}
		var r rawUnderway
		inner(v, &r)
		r.Message = cmp.Or(strings.TrimPrefix(post, ":"), r.Message)
		if u, on := r.read(now); on {
			all = append(all, u)
		}
	}
	slices.SortFunc(all, func(a, b underway) int { return cmp.Or(b.until.Compare(a.until), cmp.Compare(a.call, b.call)) })
	return all
}

// underways are the huddles going on, by conversation here. One stays in of until Teams
// says that it is over, or doesn't say that it goes on.
type underways struct {
	mu      sync.Mutex
	of      map[string]underway
	notes   map[string]huddleNote // the newest of one that began
	asked   map[string]bool       // conversations being looked at; true is once more
	calls   map[string]pastCall
	joining map[string]doorway
	ends    map[string]*time.Timer
	lost    map[string]bool // where Teams couldn't be asked: it is, once it can be
	showing sync.Mutex      // before mu: one thing is shown at a time
}

// huddleNote is what Teams wrote as a huddle began.
type huddleNote struct {
	ts, root, by string
	post         string // the channel's post it is in, as Teams has it
	at           time.Time
}

// isOf is whether n can be the note of u.
func (n huddleNote) isOf(u underway) bool {
	return time.Since(n.at) < huddleNoteIn && (u.message == "" || n.post == "" || u.message == n.post)
}

// pastCall is what is known of a call besides what its conversation says.
type pastCall struct {
	heard time.Time
	been  bool      // the viewer was in it
	told  bool      // they were told that it began
	there []string  // who was in it as they left
	ended time.Time // when it was said to be over,
	until time.Time // and until when its conversation said that it went on
}

// overBy is whether a conversation that has the call until then only hasn't taken it away
// yet. One that is renewed after its end goes on.
func (c pastCall) overBy(until, now time.Time) bool {
	return !c.ended.IsZero() && (now.Sub(c.ended) < endedFor || !until.After(c.until))
}

// endedFor is how long the end of a huddle is believed before what its conversation says.
const endedFor = time.Minute

// doorway is the huddle that the viewer has asked to go into.
type doorway struct {
	u  underway
	at time.Time
}

// underway is the huddle going on in ch.
func (b *Bridge) underway(ch string) (underway, bool) {
	s := &b.underways
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.of[ch]
	return u, ok
}

// about changes what is known of a call.
func (s *underways) about(call string, do func(*pastCall)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if s.calls == nil {
		s.calls = map[string]pastCall{}
	}
	maps.DeleteFunc(s.calls, func(_ string, c pastCall) bool { return now.Sub(c.heard) > huddleNoteIn })
	c := s.calls[call]
	c.heard = now
	do(&c)
	s.calls[call] = c
}

// pick is the one of all to show in ch, nil for none: the one that shows goes first.
func (s *underways) pick(ch string, all []underway) (found *underway) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, u := range all {
		switch {
		case s.calls[u.call].overBy(u.until, time.Now()):
		case u.call == s.of[ch].call:
			return &all[i]
		case found == nil:
			found = &all[i]
		}
	}
	return found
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
		pause := 200 * time.Millisecond // what is said of it comes together
		for tries, again := 0, true; again; tries++ {
			select {
			case <-b.ctx.Done():
				return
			case <-time.After(pause):
			}
			got := b.readUnderway(conv, tries >= 3)
			s.mu.Lock()
			again = s.asked[conv] || !got
			if again {
				s.asked[conv] = false
			} else {
				delete(s.asked, conv)
			}
			s.mu.Unlock()
			if pause = 200 * time.Millisecond; got {
				tries = -1
			} else { // as a computer that has just woken up
				pause = 5 * time.Second << tries
			}
		}
	}()
}

// again is when to look once more though none of all shows: one that was said to be over
// and is renewed goes on, which isn't believed at once. It is 0 for never.
func (s *underways) again(all []underway) (in time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, u := range all {
		if c := s.calls[u.call]; !c.ended.IsZero() && u.until.After(c.until) {
			in = max(in, time.Until(c.ended.Add(endedFor))+time.Second)
		}
	}
	return in
}

// lose keeps that Teams couldn't be asked about ch, or that it was.
func (s *underways) lose(ch string, lost bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !lost {
		delete(s.lost, ch)
		return
	}
	if s.lost == nil {
		s.lost = map[string]bool{}
	}
	s.lost[ch] = true
}

// readUnderway reports whether there is nothing more to ask. last is for the last try:
// with no answer, one that was there is so for as long as it was said to be.
func (b *Bridge) readUnderway(conv string, last bool) bool {
	ch, ok := b.idOf(conv)
	if !ok {
		return true
	}
	ctx, cancel := context.WithTimeout(b.ctx, 15*time.Second)
	defer cancel()
	var c struct {
		Properties map[string]json.RawMessage `json:"threadProperties"`
	}
	if err := b.remote.do(ctx, "huddle em andamento", "GET", audIC3, b.remote.conversation(conv, "")+"?view=msnp24Equivalent", nil, &c); err != nil {
		log.Printf("teams: %v", err)
		var st statusError
		said := errors.As(err, &st) && slices.Contains([]int{http.StatusForbidden, http.StatusNotFound, http.StatusGone}, st.status)
		if !said && !last {
			return false
		}
		b.underways.lose(ch, !said)
		if u, on := b.underway(ch); !on || u.until.After(time.Now()) {
			return true // the timer asks again
		}
	} else {
		b.underways.lose(ch, false)
	}
	all := underwayIn(c.Properties, time.Now())
	u := b.underways.pick(ch, all)
	b.huddleIs(ch, u, true)
	if in := b.underways.again(all); u == nil && in > 0 {
		s := &b.underways
		s.mu.Lock()
		if t := s.ends[ch]; t != nil {
			t.Stop()
		}
		s.ends[ch] = time.AfterFunc(in, func() { b.lookForHuddle(conv) })
		s.mu.Unlock()
	}
	return true
}

// huddlesAre takes the ones there are as the app starts.
func (b *Bridge) huddlesAre(all map[string]underway) {
	for conv, u := range all {
		if ch, ok := b.idOf(conv); ok {
			b.huddleIs(ch, &u, false)
		}
	}
}

// huddlesAgain looks at those going on once more: with the computer asleep their timers
// stop too, and nothing says that one is over. So it does where there was no network to.
func (b *Bridge) huddlesAgain() {
	s := &b.underways
	s.mu.Lock()
	all := slices.Collect(maps.Keys(s.of))
	for ch := range s.lost {
		if _, on := s.of[ch]; !on {
			all = append(all, ch)
		}
	}
	s.mu.Unlock()
	for _, ch := range all {
		b.lookForHuddle(b.teamsConv(ch))
	}
}

// huddleIs takes that u is the huddle of ch now, nil for none. news is false for what
// was there when the app started.
func (b *Bridge) huddleIs(ch string, u *underway, news bool) { b.huddleSet(ch, "", u, news) }

// huddleOver takes that call, in ch, is over, whatever the conversation goes on saying.
func (b *Bridge) huddleOver(ch, call string) {
	b.underways.about(call, func(c *pastCall) {
		c.ended = time.Now()
		if u := b.underways.of[ch]; u.call == call {
			c.until = u.until
		}
	})
	b.huddleSet(ch, call, nil, true)
	b.lookForHuddle(b.teamsConv(ch)) // a channel may have another
}

// huddleSet is huddleIs where only is the call that u is to take the place of, "" for any.
func (b *Bridge) huddleSet(ch, only string, u *underway, news bool) {
	s := &b.underways
	s.mu.Lock()
	was, had := s.of[ch]
	if only != "" && was.call != only {
		s.mu.Unlock()
		return
	}
	if u == nil {
		delete(s.of, ch)
	} else {
		if s.of == nil {
			s.of = map[string]underway{}
		}
		u.since = time.Now()
		if note := s.notes[ch]; note.isOf(*u) {
			u.since, u.note = note.at, note
		}
		if had && was.call == u.call {
			u.since = was.since
			if was.note.ts != "" {
				u.note = was.note
			}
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
	s.mu.Unlock()
	if same || !had && u == nil {
		return
	}
	if had && (u == nil || was.call != u.call) {
		log.Printf("teams: o huddle de uma conversa acabou (%s)", ch[:1])
		was.until = time.Time{}
		b.showUnderway(ch, was)
	}
	if u == nil {
		return
	}
	log.Printf("teams: há um huddle numa conversa (%s, %s, até %s, com endereço: %v)", ch[:1], cmp.Or(u.kind, "sem tipo"), u.until.Format("15:04"), u.at != "")
	b.showUnderway(ch, *u)
	if news {
		b.tellUnderway(ch, *u)
	}
}

// over is whether it ended, for what shows it.
func (u underway) over() bool { return u.until.IsZero() }

// roomIn is u as Slack has it. Teams says who began it, and not who is there; of one that
// the viewer has left, who was there then is known.
func (b *Bridge) roomIn(ch string, u underway) obj {
	s := &b.underways
	s.mu.Lock()
	past := s.calls[u.call]
	s.mu.Unlock()
	by := b.userID(u.by)
	in := []string{by}
	if past.been && (len(past.there) > 0 || u.by == b.tenant.Self) {
		in = append([]string{}, past.there...)
	}
	room := roomOf(ch, u.since)
	room["created_by"], room["participants"], room["participant_history"], room["call_family"] = by, in, in, "huddle"
	if u.over() {
		room["participants"], room["has_ended"], room["date_end"] = []string{}, true, time.Now().Unix()
	}
	return room
}

// showUnderway has the window show that there is a huddle in ch, or that it is over.
func (b *Bridge) showUnderway(ch string, u underway) {
	switch {
	case b.remote == nil:
	case b.remote.isOpen():
		b.introduce([]string{u.by})
	default: // it opens after what calls this is done
		go b.introduce([]string{u.by})
	}
	s, w := &b.underways, b.sess.World
	s.showing.Lock()
	defer s.showing.Unlock()
	now, on := b.underway(ch)
	if u.over() == (now.call == u.call) {
		return // it took long to know who began it, and it isn't so any more
	}
	room := b.roomIn(ch, u)
	if !u.over() || !on { // else another has its place
		kind := "sh_room_join"
		if u.over() {
			kind = "sh_room_leave"
			w.Underway(ch, nil)
		} else {
			w.Underway(ch, room)
		}
		if !b.lineIn(ch) { // else the line says who is in it
			w.Push(map[string]any{"type": kind, "user": b.userID(u.by), "room": room, "huddle": room})
		}
	}
	if u.note.ts != "" && w.Has(ch, u.note.ts) {
		m := huddleMessage(u.note.ts, room)
		m.ThreadTS = u.note.root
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
	note := huddleNote{ts: out.TS, root: root, by: mriOf(m.From), post: cmp.Or(rootOf(m), m.ID), at: time.UnixMilli(ms)}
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
	s.mu.Lock()
	u, on := s.of[ch]
	on = on && newest && note.isOf(u)
	earlier := false
	if on && !note.at.Before(u.note.at) {
		earlier = u.since.Sub(note.at) > time.Minute // the app opened with it going on
		u.note, u.since = note, note.at
		s.of[ch] = u
	}
	s.mu.Unlock()
	if !on {
		return false
	}
	if earlier {
		go b.showUnderway(ch, u)
	}
	*out = huddleMessage(out.TS, b.roomIn(ch, u))
	return true
}

// noteEnded takes the note of one that ended: Teams takes a while to say so of the
// conversation.
func (b *Bridge) noteEnded(m Message) {
	ch := convSlack(b, m)
	ms, _ := strconv.ParseInt(m.ID, 10, 64)
	u, on := b.underway(ch)
	if root := rootOf(m); root != "" && u.message != "" && root != u.message {
		return // another's, in another post
	}
	if on && time.UnixMilli(ms).After(u.since) {
		go b.huddleOver(ch, u.call)
	}
}

// left is after the viewer's own line in ch, with who was there: they may have stayed. One
// that never got there (been) doesn't know.
func (b *Bridge) left(ch string, there []string, been bool) {
	s := &b.underways
	if u, on := b.underway(ch); on {
		if been {
			s.about(u.call, func(c *pastCall) { c.been, c.there = true, there })
		}
		s.mu.Lock()
		if now := s.of[ch]; now.call == u.call {
			now.unseen = true
			s.of[ch] = now
		}
		s.mu.Unlock()
	}
	b.sess.World.Underway(ch, nil)
	b.lookForHuddle(b.teamsConv(ch))
}

// enters keeps the huddle that the viewer asks to go into: it may be over by the time
// there is a line, which would call everybody.
func (b *Bridge) enters(ch string) bool {
	s := &b.underways
	s.mu.Lock()
	defer s.mu.Unlock()
	u, on := s.of[ch]
	if !on {
		delete(s.joining, ch)
		return false
	}
	if s.joining == nil {
		s.joining = map[string]doorway{}
	}
	s.joining[ch] = doorway{u, time.Now()}
	return true
}

// entered is the huddle that a line to ch goes into, if it goes into one.
func (b *Bridge) entered(ch string) (underway, bool) {
	s := &b.underways
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.joining[ch]
	delete(s.joining, ch)
	if u, on := s.of[ch]; on {
		return u, true
	}
	return d.u, time.Since(d.at) < time.Minute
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
	again := false
	b.underways.about(u.call, func(c *pastCall) { again, c.told = c.told || c.been, true })
	if again {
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
	l.into, l.goes = u.at, u.call
	if l.meet == nil && u.meets() {
		l.meet = &meetingAt{thread: conv, message: cmp.Or(u.message, "0"), tenant: u.tenant, organizer: u.organizer}
	}
}

func errHuddleOver() error {
	return &huddle.CallError{Title: tr("O huddle não foi completado"), Text: tr("Este huddle já terminou.")}
}
