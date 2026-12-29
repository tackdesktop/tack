package teams

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/demo"
)

type logLine struct {
	id, from, to, dir, state, thread string
	start, answered, end             time.Time
}

func (l logLine) String() string {
	at := func(t time.Time) string {
		if t.IsZero() {
			return "0001-01-01T00:00:00Z"
		}
		return t.UTC().Format(time.RFC3339Nano)
	}
	raw, _ := json.Marshal(map[string]any{"callId": l.id, "callDirection": l.dir, "callState": l.state, "threadId": l.thread,
		"startTime": at(l.start), "connectTime": at(l.answered), "endTime": at(l.end), "originator": l.from, "target": l.to,
		"originatorParticipant": map[string]any{"id": l.from}, "targetParticipant": map[string]any{"id": l.to}})
	p, _ := json.Marshal(string(raw))
	return fmt.Sprintf(`{"id":"1","messagetype":"Text","properties":{"call-log":%s}}`, p)
}

func inLog(p *fakePage, ls ...logLine) {
	var s []string
	for _, l := range ls {
		s = append(s, l.String())
	}
	p.set("conversations/48:calllogs/messages", `{"messages":[`+strings.Join(s, ",")+`]}`)
}

type shownHuddle struct {
	TS, User string
	Room     struct {
		By     string         `json:"created_by"`
		Start  int64          `json:"date_start"`
		End    int64          `json:"date_end"`
		Ended  bool           `json:"has_ended"`
		Now    []string       `json:"participants"`
		Who    []string       `json:"participant_history"`
		Missed map[string]any `json:"missed_participants"`
	}
}

// huddlesIn are a conversation's huddle lines as the client gets them,
// oldest first, and how many messages there are in all.
func huddlesIn(t *testing.T, call func(string, ...string) map[string]any, ch string) (out []shownHuddle, all int) {
	t.Helper()
	ms := call("conversations.history", "channel", ch)["messages"].([]any)
	for _, m := range slices.Backward(ms) {
		if m.(map[string]any)["subtype"] != huddleThread {
			continue
		}
		var h shownHuddle
		raw, _ := json.Marshal(m)
		if err := json.Unmarshal(raw, &h); err != nil {
			t.Fatal(err)
		}
		out = append(out, h)
	}
	return out, len(ms)
}

func TestHuddlesOfTheLog(t *testing.T) {
	b, p, call := serveRemote(t)
	ch, _ := b.idOf(chatID)
	ana, at := b.userID("8:orgid:ana"), time.Unix(1700000001, 500e6) // between the two messages there are
	inLog(p,
		logLine{id: "long ago", from: "8:orgid:ana", to: "8:orgid:me", dir: "Incoming", state: "Missed", start: at.Add(-time.Hour), end: at.Add(-time.Hour)},
		logLine{id: "nobody", from: "8:orgid:me", to: "8:orgid:ana", dir: "Outgoing", state: "Missed", start: at, end: at.Add(30 * time.Second)},
		logLine{id: "talked", from: "8:orgid:me", to: "8:orgid:ana", dir: "Outgoing", state: "Accepted", start: at.Add(time.Minute), answered: at.Add(70 * time.Second), end: at.Add(250 * time.Second)},
		logLine{id: "group", from: "8:orgid:ana", to: "8:orgid:me", dir: "Incoming", state: "Missed", thread: "19:g@thread.v2", start: at, end: at},
		logLine{id: "stranger", from: "8:orgid:x", to: "8:orgid:me", dir: "Incoming", state: "Missed", start: at, end: at},
		logLine{id: "missed", from: "8:orgid:ana", to: "8:orgid:me", dir: "Incoming", state: "Missed", start: time.Now().Add(-time.Hour), end: time.Now().Add(-time.Hour + 20*time.Second)})
	for range 2 { // reading it again adds nothing
		if err := b.readCallLog(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	hs, all := huddlesIn(t, call, ch)
	// the page is the whole conversation: the oldest one has its place too
	if len(hs) != 4 || all != 6 {
		t.Fatalf("%d huddles in %d messages: %+v", len(hs), all, hs)
	}
	old, nobody, talked, missed := hs[0], hs[1], hs[2], hs[3]
	if old.Room.By != ana || old.Room.Missed[demo.SelfID] == nil {
		t.Errorf("one missed long ago: %+v", old)
	}
	if !slices.Equal(nobody.Room.Who, []string{demo.SelfID}) || nobody.Room.By != demo.SelfID || nobody.Room.Missed != nil || !nobody.Room.Ended {
		t.Errorf("nobody answered: %+v", nobody)
	}
	if !slices.Equal(talked.Room.Who, []string{demo.SelfID, ana}) || talked.Room.End-talked.Room.Start != 180 {
		t.Errorf("a talk of three minutes: %+v", talked)
	}
	if missed.Room.By != ana || missed.Room.Missed[demo.SelfID] == nil || !slices.Equal(missed.Room.Who, []string{ana}) {
		t.Errorf("a missed one: %+v", missed)
	}
	if n := call("client.counts")["ims"].([]any)[0].(map[string]any)["mention_count"]; n != 1.0 { // hers; a huddle's line isn't
		t.Errorf("%v unread", n)
	}
	for _, s := range b.sess.World.Summaries() {
		if s.ID == ch && s.Latest != missed.TS {
			t.Errorf("the conversation's last is %s", s.Latest)
		}
	}
	past := call("huddles.history")["huddles"].([]any)
	if len(past) != 4 || past[0].(map[string]any)["created_by"] != ana {
		t.Errorf("the Huddles page has %d", len(past))
	}
	if err := b.React(ch, talked.TS, "+1", true); err == nil {
		t.Error("a reaction to what Teams doesn't have")
	}
	if q := b.quoted(ch, talked.TS); q != "" {
		t.Errorf("an answer quotes it: %s", q)
	}
}

// A huddle older than the page shown waits for its own page: a line there
// would have the messages in between skipped.
func TestHuddleBeforeThePage(t *testing.T) {
	b, p, call := serveRemote(t)
	ch, _ := b.idOf(chatID)
	p.set("conversations/"+chatID+"/messages", strings.Replace(p.answer["conversations/"+chatID+"/messages"], `{"messages"`, `{"_metadata":{"backwardLink":"https://teams.microsoft.com/api/chatsvc/br/v1/users/ME/conversations/`+chatID+`/messages?older=1"},"messages"`, 1))
	p.set("conversations/"+chatID+"/messages?older=1", `{"messages":[{"id":"1600000000000","messagetype":"Text","content":"antiga","from":"8:orgid:ana"}]}`)
	at := time.Unix(1650000000, 0)
	inLog(p, logLine{id: "a", from: "8:orgid:me", to: "8:orgid:ana", dir: "Outgoing", state: "Missed", start: at, end: at.Add(time.Second)})
	if err := b.readCallLog(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := b.load(ch, false); err != nil {
		t.Fatal(err)
	}
	ts := huddleRow{start: at}.ts()
	if b.sess.World.Has(ch, ts) {
		t.Fatal("shown before its page")
	}
	if _, err := b.load(ch, true); err != nil {
		t.Fatal(err)
	}
	if !b.sess.World.Has(ch, ts) {
		t.Error("its page came without it")
	}
	if got := strings.Join(texts(call("conversations.history", "channel", ch)), "|"); !strings.HasPrefix(got, "oi|a &lt; b|") || !strings.HasSuffix(got, "|antiga") {
		t.Errorf("order: %s", got)
	}
}

// A huddle of this app has its line from the first ring on, and the call log
// doesn't bring a second one.
func TestHuddleGoing(t *testing.T) {
	b, p, call := serveRemote(t)
	ch, _ := b.idOf(chatID)
	ana, me, start := b.userID("8:orgid:ana"), demo.SelfID, time.Now()
	one := func(step string) shownHuddle {
		t.Helper()
		hs, _ := huddlesIn(t, call, ch)
		if len(hs) != 1 {
			t.Fatalf("%s: %d lines", step, len(hs))
		}
		return hs[0]
	}
	b.going(ch, me, start.Add(-time.Minute), []string{me}, false, true)
	if hs, _ := huddlesIn(t, call, ch); len(hs) != 0 {
		t.Fatal("one that never rang left a line")
	}
	news := b.sess.World.ActivityCount()
	b.going(ch, me, start, []string{me}, false, false)
	if n := b.sess.World.ActivityCount(); n != news {
		t.Errorf("%d new in Activity", n-news)
	}
	if h := one("ringing"); h.Room.Ended || !slices.Equal(h.Room.Now, []string{me}) {
		t.Errorf("ringing: %+v", h)
	}
	b.going(ch, me, start, []string{me, ana}, true, false)
	entry := logLine{id: "x", from: "8:orgid:me", to: "8:orgid:ana", dir: "Outgoing", state: "Accepted", start: start.Add(4 * time.Second), answered: start.Add(5 * time.Second), end: start.Add(6 * time.Second)}
	inLog(p, entry)
	_ = b.readCallLog(context.Background())
	if h := one("talking"); h.Room.Ended || !slices.Equal(h.Room.Now, []string{me, ana}) {
		t.Errorf("talking: %+v", h)
	}
	b.going(ch, me, start, []string{me}, true, false) // they left first
	b.going(ch, me, start, []string{me}, true, true)
	_ = b.readCallLog(context.Background())
	if h := one("over"); !h.Room.Ended || len(h.Room.Now) != 0 || !slices.Equal(h.Room.Who, []string{me, ana}) {
		t.Errorf("over: %+v", h)
	}
}

func TestGroupHuddle(t *testing.T) {
	b, _, _ := serveRemote(t)
	const over = `<ended/><partlist alt="" count="2"><part identity="8:orgid:me"><name>8:orgid:me</name><displayName>Alex</displayName><duration>700</duration></part>` +
		`<part identity="8:orgid:rui"><displayName>Rui &amp; Cia</displayName><duration>754.4</duration></part><part identity="28:bot"><duration>1</duration></part></partlist>`
	note := func(id, content string) rawMessage {
		return rawMessage{ID: id, From: "https://x/contacts/8:orgid:ana", MessageType: "Event/Call", Content: content, ConversationLink: "https://x/conversations/" + chatID}
	}
	m, _, _, ok := b.translate(note("1700000900000", over))
	var h shownHuddle
	_ = json.Unmarshal(m.Room, &h.Room)
	if !ok || m.Subtype != huddleThread || h.Room.By != b.userID("8:orgid:ana") || h.Room.End-h.Room.Start != 755 && h.Room.End-h.Room.Start != 754 ||
		!slices.Equal(h.Room.Who, []string{demo.SelfID, b.userID("8:orgid:rui")}) || b.nameOf(b.userID("8:orgid:rui")) != "Rui & Cia" {
		t.Errorf("%+v %+v", m, h)
	}
	if m, _, _, _ := b.translate(note("1", `<partlist alt=""></partlist>`)); m.Subtype != "" || !strings.Contains(m.Text, "📞") {
		t.Errorf("one that began: %+v", m)
	}
	got := began([]rawMessage{note("5", `<partlist/>`), note("4", `<ended/>`), note("3", `<partlist/>`), note("2", `<partlist/>`), {ID: "1", MessageType: "Text"}})
	if len(got) != 1 || !got["3"] {
		t.Errorf("lines left out: %v", got)
	}
}

// The log is written as a call ends: its own time does for an end it lacks.
func TestLogWithoutAnEnd(t *testing.T) {
	at := time.UnixMilli(1700000000000)
	line := logLine{id: "a", from: "8:orgid:ana", dir: "Incoming", state: "Missed", start: at}.String()
	if c := callsIn(rawsOf(t, line))[0]; !c.End.IsZero() {
		t.Errorf("an end from nowhere: %v", c.End)
	}
	line = strings.Replace(line, `"id":"1"`, `"id":"1700000020000"`, 1)
	if c := callsIn(rawsOf(t, line))[0]; c.End.Sub(at) != 20*time.Second || !c.missed() {
		t.Errorf("%+v", c)
	}
}

func rawsOf(t *testing.T, s string) []rawMessage {
	t.Helper()
	var m rawMessage
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return []rawMessage{m}
}
