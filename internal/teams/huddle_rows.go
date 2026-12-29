package teams

import (
	"cmp"
	"context"
	"encoding/json"
	"html"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/slack"
)

// A huddle leaves a line in its conversation: who was in it and for how long,
// or that the viewer missed it. In a group Teams writes a message about it.
// Between two people it writes none, and the line is made here, from Teams'
// call log and from the huddles this app carries.

const huddleThread = "huddle_thread"

// huddleRow is a huddle between the viewer and somebody else.
type huddleRow struct {
	id     string    // in the call log, once it is there
	start  time.Time // it began to ring: where its line is
	up     time.Time // it was answered
	end    time.Time
	by     string // who called; people are Slack ids
	who    []string
	missed bool
}

type huddleRows struct {
	mu sync.Mutex
	of map[string][]huddleRow // by conversation
}

const (
	sameHuddle = 20 * time.Second // our clock and Teams' about one huddle
	logSize    = 100
)

func (r huddleRow) ts() string {
	ts, _ := slackTS(strconv.FormatInt(r.start.UnixMilli(), 10))
	return ts
}

// room is the huddle as Slack has it in a message.
func (r huddleRow) room(ch string) obj {
	began := r.start
	if !r.up.IsZero() {
		began = r.up
	}
	o := roomOf(ch, began)
	o["id"], o["created_by"], o["participant_history"], o["participants"] = slackID("R", ch+r.ts()), r.by, r.who, []string{}
	o["channel_type"], o["call_family"], o["thread_root_ts"] = "im", "huddle", r.ts()
	if r.end.IsZero() {
		o["participants"] = r.who
	} else {
		o["has_ended"], o["date_end"] = true, max(r.end.Unix(), began.Unix())
	}
	if r.missed {
		o["missed_participants"] = obj{demo.SelfID: obj{}}
	}
	return o
}

// huddleMessage is a huddle's line. It is nobody's: as in Slack it is never
// unread, and the viewer's own would have the conversation read.
func huddleMessage(ts string, room obj) slack.Message {
	raw, _ := json.Marshal(room)
	return slack.Message{Type: "message", Subtype: huddleThread, TS: ts, User: appID, Text: say("A huddle happened", "Um huddle aconteceu"), Room: raw}
}

func (r huddleRow) message(ch string) slack.Message { return huddleMessage(r.ts(), r.room(ch)) }

// opened is when the app started.
func (b *Bridge) opened() time.Time {
	ms, _ := strconv.ParseInt(b.bornAt, 10, 64)
	return time.UnixMilli(ms)
}

// placeHuddle shows r in ch, where its time has it. One from before what is
// loaded waits for the page it belongs to, or that page would be skipped.
func (b *Bridge) placeHuddle(ch string, r huddleRow) {
	w, m := b.sess.World, r.message(ch)
	switch {
	case w.Has(ch, m.TS):
		w.Place(ch, m)
	case r.start.After(b.opened()):
		w.OpenConv(ch)
		w.Receive(ch, m)
	case w.Covers(ch, m.TS):
		w.Place(ch, m)
	}
}

// fillHuddles puts in a page just loaded the huddles of its time; all is for
// a conversation with nothing older.
func (b *Bridge) fillHuddles(ch string, all bool) {
	h := &b.huddles
	h.mu.Lock()
	defer h.mu.Unlock()
	w := b.sess.World
	var ms []slack.Message
	for _, r := range h.of[ch] {
		if !w.Has(ch, r.ts()) && (all || w.Covers(ch, r.ts())) {
			ms = append(ms, r.message(ch))
		}
	}
	if len(ms) > 0 {
		w.Merge(ch, ms, nil)
	}
}

// isHuddleRow reports a line Teams doesn't know: nobody can react to it.
func (b *Bridge) isHuddleRow(ch, ts string) bool {
	h := &b.huddles
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.ContainsFunc(h.of[ch], func(r huddleRow) bool { return r.ts() == ts })
}

// going follows a huddle this app carries. who are the people in it now.
func (b *Bridge) going(ch, by string, start time.Time, who []string, up, ended bool) {
	h := &b.huddles
	h.mu.Lock()
	defer h.mu.Unlock()
	i := slices.IndexFunc(h.of[ch], func(r huddleRow) bool { return r.start.Equal(start) })
	if i < 0 {
		if ended {
			return // it never rang
		}
		h.add(ch, huddleRow{start: start, by: by})
		i = len(h.of[ch]) - 1
	}
	r := &h.of[ch][i]
	for _, u := range who {
		if !slices.Contains(r.who, u) {
			r.who = append(r.who, u)
		}
	}
	if up && r.up.IsZero() {
		r.up = time.Now()
	}
	shown := *r
	if shown.who = who; ended {
		r.end = time.Now()
		shown = *r
	}
	b.placeHuddle(ch, shown)
	if ended {
		b.listHuddles()
	}
}

func (h *huddleRows) add(ch string, r huddleRow) {
	if h.of == nil {
		h.of = map[string][]huddleRow{}
	}
	h.of[ch] = append(h.of[ch], r)
}

// readCallLog brings the huddles of the call log.
func (b *Bridge) readCallLog(ctx context.Context) error {
	calls, err := b.remote.callLog(ctx, logSize)
	if err != nil {
		return err
	}
	b.logged(calls)
	return nil
}

// logged takes what the call log says.
func (b *Bridge) logged(calls []loggedCall) {
	h := &b.huddles
	h.mu.Lock()
	defer h.mu.Unlock()
	fresh := 0
	for _, c := range calls {
		if c.End.IsZero() || c.ID == "" || isGroup(c.Thread) {
			continue
		}
		with := c.To
		if c.In {
			with = c.Peer
		}
		ch, ok := b.directWith(b.userID(with))
		if with == "" || !ok {
			continue
		}
		r := huddleRow{id: c.ID, start: c.Start, up: c.Answered, end: c.End, by: demo.SelfID, who: []string{demo.SelfID}, missed: c.missed()}
		if c.In {
			r.by, r.who = b.userID(with), []string{b.userID(with)}
		}
		if c.Connected {
			r.who = []string{demo.SelfID, b.userID(with)}
		}
		if i := h.find(ch, r); i < 0 {
			h.add(ch, r)
			fresh++
		} else if old := &h.of[ch][i]; old.end.IsZero() { // going on here
			continue
		} else if old.id == "" { // seen here, where more is known of it
			old.id, old.missed = r.id, r.missed
			r = *old
		} else {
			r.start = old.start // its line stays where it is
			*old = r
		}
		b.placeHuddle(ch, r)
	}
	if fresh > 0 {
		log.Printf("teams: %d huddles do registro de chamadas (%d lidos)", fresh, len(calls))
		b.listHuddles()
	}
}

// find is the place of the huddle r tells of, -1 when it is a new one.
func (h *huddleRows) find(ch string, r huddleRow) int {
	near, at := sameHuddle, -1
	for i, o := range h.of[ch] {
		if o.id == r.id {
			return i
		}
		if d := o.start.Sub(r.start).Abs(); o.id == "" && o.by == r.by && d < near {
			near, at = d, i
		}
	}
	return at
}

func isGroup(thread string) bool {
	return strings.Contains(thread, "@thread.")
}

// listHuddles tells the Huddles page. Called with b.huddles.mu held.
func (b *Bridge) listHuddles() {
	type entry struct {
		at   time.Time
		room obj
	}
	var all []entry
	for ch, rs := range b.huddles.of {
		for _, r := range rs {
			if !r.end.IsZero() {
				all = append(all, entry{r.start, r.room(ch)})
			}
		}
	}
	slices.SortFunc(all, func(x, y entry) int { return y.at.Compare(x.at) })
	out := make([]map[string]any, 0, len(all))
	for _, e := range all {
		out = append(out, e.room)
	}
	b.sess.World.SetHuddles(out)
}

// callNote is what Teams writes in a group about a call that ended there.
type callNote struct {
	missed bool
	length time.Duration
	parts  []callPart
}

type callPart struct{ mri, name string }

var (
	callParts    = regexp.MustCompile(`(?s)<part\b[^>]*\bidentity="([^"]*)"[^>]*>(.*?)</part>`)
	callPartName = regexp.MustCompile(`(?s)<displayName>(.*?)</displayName>`)
)

// noteOf reads an Event/Call message; ok is false for one of a call that began.
func noteOf(content string) (n callNote, ok bool) {
	missed := strings.Contains(content, "<missed") || strings.Contains(content, `type="missed"`)
	if !missed && !strings.Contains(content, "<ended") && !strings.Contains(content, "callEnded") {
		return n, false
	}
	n.missed = missed
	for _, d := range callLength.FindAllStringSubmatch(content, -1) {
		if v, err := strconv.ParseFloat(d[1], 64); err == nil {
			n.length = max(n.length, time.Duration(v*float64(time.Second)))
		}
	}
	for _, p := range callParts.FindAllStringSubmatch(content, -1) {
		if !strings.HasPrefix(p[1], "8:") {
			continue // not a person
		}
		name := ""
		if m := callPartName.FindStringSubmatch(p[2]); m != nil {
			name = html.UnescapeString(m[1])
		}
		n.parts = append(n.parts, callPart{html.UnescapeString(p[1]), name})
	}
	return n, true
}

// noted makes out the line of a group's huddle.
func (b *Bridge) noted(out *slack.Message, m Message) {
	n := *m.call
	ms, _ := strconv.ParseInt(m.ID, 10, 64)
	end := time.UnixMilli(ms)
	who := []string{}
	for _, p := range n.parts {
		b.meet(p.mri, p.name)
		who = append(who, b.userID(p.mri))
	}
	by := b.userID(mriOf(m.From))
	if len(who) == 0 {
		who = []string{by}
	}
	room := roomOf(cmp.Or(convSlack(b, m), "C"), end.Add(-n.length))
	room["id"], room["created_by"], room["participants"], room["participant_history"] = slackID("R", m.ID), by, []string{}, who
	room["has_ended"], room["date_end"], room["call_family"] = true, end.Unix(), "huddle"
	if n.missed {
		room["missed_participants"] = obj{demo.SelfID: obj{}}
	}
	*out = huddleMessage(out.TS, room)
}

func convSlack(b *Bridge, m Message) string {
	ch, _ := b.idOf(convIn(m.ConversationLink))
	return ch
}

// dropBegan takes the notes in over out of ch.
func (b *Bridge) dropBegan(ch string, over map[string]bool) {
	for id := range over {
		if ts, err := slackTS(id); err == nil && b.sess.World.Has(ch, ts) {
			b.sess.World.Remove(ch, ts)
		}
	}
}

// began are the notes of a page that a call began, when another says it
// ended: one line is enough.
func began(raws []rawMessage) map[string]bool {
	out := map[string]bool{}
	ended := ""
	ids := slices.Clone(raws)
	slices.SortStableFunc(ids, func(x, y rawMessage) int { return strings.Compare(y.ID, x.ID) }) // newest first
	for _, m := range ids {
		if m.MessageType != "Event/Call" {
			continue
		}
		if _, over := noteOf(m.Content); over {
			ended = m.ID
		} else if ended != "" {
			out[m.ID], ended = true, ""
		}
	}
	return out
}
