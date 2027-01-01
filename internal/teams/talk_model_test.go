package teams

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/store"
)

// Messages are written, changed, taken back and reacted to, in Teams and here, in any order,
// and some of what Teams tells of it is lost on the way. What the window has in the end is
// what Teams has.

type chatLine struct {
	id      int64
	by      string
	text    string
	root    int64 // the post it answers, in a channel
	gone    bool
	version int
	client  string              // the number it was sent with
	reacts  map[string][]string // key -> who, in order
}

type room struct {
	id, ch     string
	channel    bool
	said       []*chatLine
	read, mark string // how far the viewer read in Teams
}

func (p *room) find(id string) *chatLine {
	for _, l := range p.said {
		if strconv.FormatInt(l.id, 10) == id {
			return l
		}
	}
	return nil
}

// some is one of the last messages that are still there, by somebody when by isn't "".
func (p *room) some(r *rand.Rand, by string) *chatLine {
	var ls []*chatLine
	for _, l := range p.said[max(0, len(p.said)-8):] {
		if !l.gone && (by == "" || l.by == by) {
			ls = append(ls, l)
		}
	}
	if len(ls) == 0 {
		return nil
	}
	return ls[r.Intn(len(ls))]
}

type writtenTeams struct {
	mu    sync.Mutex
	rooms []*room
	clock int64
	luck  *rand.Rand // what is read fails now and then, unless calm
	calm  bool

	meanwhile func() error // Tack's own look at what is new
}

func (w *writtenTeams) say(p *room, by, text string, root int64) *chatLine {
	w.clock = max(w.clock+7, time.Now().UnixMilli())
	l := &chatLine{id: w.clock, by: by, text: text, root: root, version: 1, reacts: map[string][]string{}}
	if text == "" {
		l.text = fmt.Sprintf("m%d", l.id)
	}
	p.said = append(p.said, l)
	return l
}

func (w *writtenTeams) raw(p *room, l *chatLine) obj {
	id := strconv.FormatInt(l.id, 10)
	m := obj{"id": id, "messagetype": "RichText/Html", "content": "<p>" + l.text + "</p>", "from": "https://x/v1/users/ME/contacts/" + l.by,
		"conversationLink": "https://x/v1/users/ME/conversations/" + p.id, "version": l.id + int64(l.version)}
	props := obj{}
	if l.client != "" {
		m["clientmessageid"] = l.client
	}
	if l.version > 1 {
		props["edittime"] = strconv.FormatInt(l.id+int64(l.version), 10)
	}
	var es []obj
	for _, k := range []string{"like", "heart"} {
		var us []obj
		for _, u := range l.reacts[k] {
			us = append(us, obj{"mri": u, "time": l.id})
		}
		if len(us) > 0 {
			es = append(es, obj{"key": k, "users": us})
		}
	}
	if len(es) > 0 {
		props["emotions"] = es
	}
	if l.root != 0 {
		root := strconv.FormatInt(l.root, 10)
		m["rootMessageId"], m["parentMessageId"] = root, root
		m["conversationLink"] = "https://x/v1/users/ME/conversations/" + p.id + ";messageid=" + root
	}
	if l.gone {
		m["content"], m["deletetime"] = "", l.id+1
		props = obj{"deletetime": strconv.FormatInt(l.id+1, 10)}
	}
	m["properties"] = props
	return m
}

var (
	writtenRe = regexp.MustCompile(`/conversations/([^/?]+)/messages(?:/([0-9]+))?(/properties)?(?:\?(.*))?$`)
	tagsRe    = regexp.MustCompile(`<[^>]*>`)
)

func (w *writtenTeams) answer(method, u, body string, _ bool) (int, string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := func(v any) (int, string) {
		raw, _ := json.Marshal(v)
		return http.StatusOK, string(raw)
	}
	if method == "GET" && !w.calm && w.luck.Intn(12) == 0 {
		return http.StatusServiceUnavailable, "null"
	}
	if method == "GET" && strings.Contains(u, "/users/ME/conversations?view=") {
		list := []obj{}
		ps := slices.Clone(w.rooms)
		last := func(p *room) *chatLine { return p.said[len(p.said)-1] }
		slices.SortFunc(ps, func(x, y *room) int { return int(last(y).id - last(x).id) })
		for _, p := range ps {
			list = append(list, obj{"id": p.id, "lastMessage": w.raw(p, last(p)), "properties": obj{"consumptionhorizon": p.read, "consumptionHorizonBookmark": p.mark}})
		}
		return out(obj{"conversations": list})
	}
	m := writtenRe.FindStringSubmatch(u)
	if m == nil {
		return 0, ""
	}
	conv, thread, _ := strings.Cut(m[1], ";messageid=")
	i := slices.IndexFunc(w.rooms, func(p *room) bool { return p.id == conv })
	if i < 0 {
		return 0, ""
	}
	p := w.rooms[i]
	if m[2] == "" && method == "POST" {
		var in struct {
			Content string `json:"content"`
			Client  string `json:"clientmessageid"`
		}
		_ = json.Unmarshal([]byte(body), &in)
		root, _ := strconv.ParseInt(thread, 10, 64)
		lost := w.luck.Intn(12)
		if lost == 0 && !w.calm { // it didn't get there
			return http.StatusServiceUnavailable, "null"
		}
		l := w.say(p, me, strings.TrimSpace(tagsRe.ReplaceAllString(in.Content, "")), root)
		l.client = in.Client
		if lost < 4 && !w.calm { // what is read meanwhile has it already
			w.mu.Unlock()
			_ = w.meanwhile()
			w.mu.Lock()
		}
		if lost == 1 && !w.calm { // it did, and nobody said so
			return http.StatusGatewayTimeout, "null"
		}
		return out(obj{"OriginalArrivalTime": l.id})
	}
	if m[2] == "" {
		size := 20
		if n := sizeRe.FindStringSubmatch(u); n != nil {
			size, _ = strconv.Atoi(n[1])
		}
		ms := []obj{}
		for _, l := range slices.Backward(p.said) {
			if id := strconv.FormatInt(l.id, 10); thread != "" && id != thread && strconv.FormatInt(l.root, 10) != thread {
				continue
			}
			if ms = append(ms, w.raw(p, l)); len(ms) == size {
				break
			}
		}
		return out(obj{"messages": ms})
	}
	l := p.find(m[2])
	if l == nil || l.gone && method != "GET" {
		return http.StatusNotFound, "null"
	}
	if method != "GET" && !w.calm {
		switch w.luck.Intn(12) {
		case 0: // it didn't get there
			return http.StatusServiceUnavailable, "null"
		case 1: // it did, and nobody said so
			did := out
			out = func(v any) (int, string) { did(v); return http.StatusGatewayTimeout, "null" }
		}
	}
	switch {
	case method == "GET":
		return out(w.raw(p, l))
	case m[3] != "":
		var in struct {
			Emotions struct {
				Key string `json:"key"`
			} `json:"emotions"`
		}
		_ = json.Unmarshal([]byte(body), &in)
		l.react(in.Emotions.Key, me, method == "PUT")
		return out(nil)
	case method == "PUT":
		var in struct {
			Content string `json:"content"`
		}
		_ = json.Unmarshal([]byte(body), &in)
		l.text, l.version = strings.TrimSpace(tagsRe.ReplaceAllString(in.Content, "")), l.version+1
		return out(nil)
	case method == "DELETE":
		l.gone = true
		return out(nil)
	}
	return 0, ""
}

func (l *chatLine) react(key, who string, add bool) {
	l.reacts[key] = slices.DeleteFunc(slices.Clone(l.reacts[key]), func(u string) bool { return u == who })
	if add {
		l.reacts[key] = append(l.reacts[key], who)
	}
}

// shown is a message as both sides tell of it.
func shown(ts, text string, reactions []string, answers int) string {
	slices.Sort(reactions)
	return fmt.Sprintf("%s %q %v %d", ts, text, reactions, answers)
}

var reactionNames = map[string]string{"like": "+1", "heart": "heart"}

func (l *chatLine) shown(p *room) string {
	ts, _ := slackTS(strconv.FormatInt(l.id, 10))
	var rs []string
	for k, us := range l.reacts {
		if len(us) > 0 {
			rs = append(rs, fmt.Sprintf("%s:%d:%v", reactionNames[k], len(us), slices.Contains(us, me)))
		}
	}
	n := 0
	for _, x := range p.said {
		if x.root == l.id && !x.gone {
			n++
		}
	}
	return shown(ts, l.text, rs, n)
}

func shownHere(m slack.Message, self string) string {
	var rs []string
	for _, r := range m.Reactions {
		name, _, _ := strings.Cut(r.Name, "::")
		if name == "thumbsup" {
			name = "+1"
		}
		rs = append(rs, fmt.Sprintf("%s:%d:%v", name, len(r.Users), slices.Contains(r.Users, self)))
	}
	n := 0
	if m.ThreadTS == "" || m.ThreadTS == m.TS {
		n = m.ReplyCount
	}
	return shown(m.TS, m.Text, rs, n)
}

func TestTalkModel(t *testing.T) {
	rounds, turns := 6, 30
	if n, err := strconv.Atoi(os.Getenv("TACK_TALK_ROUNDS")); err == nil {
		rounds = n
	}
	from, _ := strconv.Atoi(os.Getenv("TACK_TALK_FROM"))
	for seed := int64(from); seed < int64(from+rounds); seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { talkModel(t, rand.New(rand.NewSource(seed)), turns) })
	}
}

func talkModel(t *testing.T, r *rand.Rand, turns int) {
	b, p, call := serveRemoteAs(t, true)
	w := &writtenTeams{clock: time.Now().UnixMilli(), luck: rand.New(rand.NewSource(r.Int63())), calm: true}
	for _, id := range []string{chatID, "19:t@thread.tacv2"} {
		k := &room{id: id, ch: b.byConv[id], channel: strings.HasSuffix(id, "tacv2")}
		w.rooms = append(w.rooms, k)
		w.say(k, "8:orgid:ana", "", 0)
	}
	p.mu.Lock()
	p.hook = w.answer
	p.mu.Unlock()
	c, err := b.Session().NewClient()
	if err != nil {
		t.Fatal(err)
	}
	svc := core.New(c, store.New(t.TempDir()))
	t.Cleanup(svc.Shutdown)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := svc.Boot(ctx); err != nil {
		t.Fatal(err)
	}
	svc.NotSlack = true
	svc.SetRealtime(true)
	evs, stop := svc.Subscribe()
	defer stop()
	var heardMu sync.Mutex
	heard := map[string]int{} // what the window was told of as news, by its time
	go func() {
		for ev := range evs {
			heardMu.Lock()
			switch {
			case ev.Type == "message" && ev.Msg != nil && ev.ClientMsgID == "":
				heard[ev.Channel+" "+ev.TS]++
			case ev.Type == "desktop_notification":
				var e struct {
					TS string `json:"ts"`
				}
				_ = json.Unmarshal(ev.Raw, &e)
				heard["answer "+ev.Channel+" "+e.TS]++
			}
			heardMu.Unlock()
		}
	}()
	eventually(t, "no socket", func() bool { return b.Session().FS.Sockets() > 0 })
	go b.drain(ctx)
	if err := b.poll(ctx, false); err != nil {
		t.Fatal(err)
	}
	for _, k := range w.rooms {
		if _, err := svc.Refresh(ctx, k.ch); err != nil {
			t.Fatal(err)
		}
	}
	peace := func(on bool) {
		w.mu.Lock()
		w.calm = on
		w.mu.Unlock()
	}
	w.meanwhile = func() error {
		p.mu.Unlock() // held around an answer
		defer p.mu.Lock()
		return b.poll(ctx, false)
	}
	peace(false)
	type unsent struct{ ch, cid, text string }
	var failed []unsent
	var did []string
	note := func(f string, args ...any) { did = append(did, fmt.Sprintf(f, args...)) }
	self := b.userID(me)
	for range turns {
		for range 1 + r.Intn(4) {
			w.mu.Lock()
			k := w.rooms[r.Intn(len(w.rooms))]
			name := map[bool]string{true: "channel", false: "chat"}[k.channel]
			tell := func(kind string, l *chatLine) {
				switch r.Intn(10) {
				case 0, 1: // lost
					note("    and nobody was told")
				default:
					go b.pushed(`{"channel":"event","eventKind":"` + kind + `","conversationId":"` + k.id + `","messageId":"` + strconv.FormatInt(l.id, 10) + `"}`)
				}
			}
			root := int64(0)
			if x := k.some(r, ""); k.channel && x != nil && r.Intn(2) == 0 {
				if root = x.root; root == 0 {
					root = x.id
				}
			}
			// what the window has of a message, to act on it here
			here := func(l *chatLine) (ts string, ok bool) {
				if l == nil {
					return "", false
				}
				ts, _ = slackTS(strconv.FormatInt(l.id, 10))
				m, ok := svc.S.FindHeld(k.ch, ts)
				return ts, ok && m.Subtype != "tombstone"
			}
			switch n := r.Intn(16); {
			case n < 4:
				l := w.say(k, "8:orgid:ana", "", root)
				note("%s: ana says %d (in %d)", name, l.id, root)
				tell("new_message", l)
			case n == 4:
				l := w.say(k, me, "", root)
				note("%s: the viewer says %d in Teams (in %d)", name, l.id, root)
				tell("new_message", l)
			case n == 5:
				if l := k.some(r, "8:orgid:ana"); l != nil {
					l.version++
					l.text = fmt.Sprintf("m%d, %d", l.id, l.version)
					note("%s: ana changes %d to %q", name, l.id, l.text)
					tell("message_update", l)
				}
			case n == 6:
				if l := k.some(r, "8:orgid:ana"); l != nil {
					l.gone = true
					note("%s: ana takes back %d", name, l.id)
					tell("message_update", l)
				}
			case n < 9:
				if l := k.some(r, ""); l != nil {
					key, add := []string{"like", "heart"}[r.Intn(2)], r.Intn(3) > 0
					l.react(key, "8:orgid:ana", add)
					note("%s: ana reacts to %d with %s: %v", name, l.id, key, add)
					tell("message_update", l)
				}
			case n < 12:
				ts := ""
				if root != 0 {
					var ok bool
					if ts, ok = here(k.find(strconv.FormatInt(root, 10))); !ok {
						break
					}
				}
				text := fmt.Sprintf("h%d", r.Int63n(1e9))
				note("%s: written here: %s (in %d)", name, text, root)
				w.mu.Unlock()
				cid := fmt.Sprintf("client-%d", r.Int63())
				if _, err := svc.Send(ctx, core.SendOpts{Channel: k.ch, Text: text, ThreadTS: ts, ClientMsgID: cid}); err != nil {
					did = append(did, "    and it failed: "+err.Error())
					failed = append(failed, unsent{k.ch, cid, text})
				}
				if len(failed) > 0 && r.Intn(2) == 0 { // Retry, where it is offered
					f := failed[0]
					failed = failed[1:]
					_, err := svc.Resend(ctx, f.ch, f.cid)
					note("    %s sent again: %v", f.text, err)
				}
				w.mu.Lock()
			case n == 12:
				l := k.some(r, me)
				if ts, ok := here(l); ok {
					text := fmt.Sprintf("e%d", r.Int63n(1e9))
					note("%s: %d changed here to %s", name, l.id, text)
					w.mu.Unlock()
					if err := svc.Edit(ctx, k.ch, ts, text, nil); err != nil {
						did = append(did, "    and it failed: "+err.Error())
					}
					w.mu.Lock()
				}
			case n == 13:
				l := k.some(r, me)
				if ts, ok := here(l); ok {
					note("%s: %d taken back here", name, l.id)
					w.mu.Unlock()
					if err := svc.Delete(ctx, k.ch, ts); err != nil {
						did = append(did, "    and it failed: "+err.Error())
					}
					w.mu.Lock()
				}
			default:
				l := k.some(r, "")
				if ts, ok := here(l); ok {
					nm, add := []string{"+1", "heart"}[r.Intn(2)], r.Intn(3) > 0
					note("%s: reacted here to %d with %s: %v", name, l.id, nm, add)
					w.mu.Unlock()
					if err := svc.React(ctx, k.ch, ts, nm, add); err != nil {
						did = append(did, "    and it failed: "+err.Error())
					}
					w.mu.Lock()
				}
			}
			w.mu.Unlock()
			time.Sleep(time.Duration(r.Intn(8)) * time.Millisecond)
		}
		if r.Intn(2) == 0 {
			if err := b.poll(ctx, false); err != nil {
				did = append(did, "    and what was asked failed: "+err.Error())
			}
		}
		if r.Intn(3) > 0 {
			continue
		}
		peace(true)
		for _, k := range w.rooms { // the viewer opens it, and looks for a while
			b.mu.Lock()
			b.open = k.ch
			b.mu.Unlock()
			why := ""
			for end := time.Now().Add(3 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				if err := b.poll(ctx, true); err != nil {
					t.Fatal(err)
				}
				if why = w.differs(k, svc, self, call); why == "" {
					heardMu.Lock()
					why = w.untold(k, heard)
					heardMu.Unlock()
				}
				if why == "" || time.Now().After(end) {
					break
				}
			}
			if why != "" {
				var between []string // what the window was told from
				for _, m := range b.sess.World.Latest(k.ch, 16) {
					between = append(between, shownHere(m, self))
				}
				t.Fatalf("%s\non the way:\n  %s\nafter:\n%s", why, strings.Join(between, "\n  "), strings.Join(did[max(0, len(did)-40):], "\n"))
			}
		}
		peace(false)
	}
}

// untold is what somebody else said in k that the window wasn't told of as news once: that
// is what notifies.
func (w *writtenTeams) untold(k *room, heard map[string]int) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, l := range k.said[1:] { // the first was there before
		ts, _ := slackTS(strconv.FormatInt(l.id, 10))
		if n := heard[k.ch+" "+ts]; l.by != me && (n > 1 || n == 0 && !l.gone) {
			return fmt.Sprintf("%s: %s (in %d, gone %v) was news %d times", k.id, l.text, l.root, l.gone, n)
		}
		if l.by == me || l.root == 0 {
			continue
		}
		n, root := heard["answer "+k.ch+" "+ts], k.find(strconv.FormatInt(l.root, 10))
		if mine := root != nil && root.by == me && !root.gone; n > 1 || mine && n == 0 && !l.gone {
			return fmt.Sprintf("%s: %s, in the thread %d (the viewer's: %v), notified %d times", k.id, l.text, l.root, mine, n)
		}
	}
	return ""
}

// differs is what of k's last messages isn't here as it is in Teams.
func (w *writtenTeams) differs(k *room, svc *core.App, self string, call func(string, ...string) map[string]any) string {
	type thread struct {
		ts   string
		want []string
	}
	w.mu.Lock() // not held while asking: Teams answers under it
	var want, got []string
	var threads []thread
	from := max(0, len(k.said)-16)
	oldest, _ := slackTS(strconv.FormatInt(k.said[from].id, 10))
	for _, l := range k.said[from:] {
		if l.gone || l.root != 0 {
			continue
		}
		want = append(want, l.shown(k))
		th := thread{}
		th.ts, _ = slackTS(strconv.FormatInt(l.id, 10))
		for _, x := range k.said {
			if x.root == l.id && !x.gone {
				th.want = append(th.want, x.shown(k))
			}
		}
		if len(th.want) > 0 {
			threads = append(threads, th)
		}
	}
	w.mu.Unlock()
	if tl := svc.S.Timeline(k.ch); tl != nil {
		for _, m := range tl.Msgs {
			if m.TS < oldest || m.Subtype == "tombstone" || m.ThreadTS != "" && m.ThreadTS != m.TS {
				continue
			}
			if m.IsPending && !slices.ContainsFunc(want, func(s string) bool { return strings.Contains(s, strconv.Quote(m.Text)) }) {
				continue // it failed, says so, and isn't there
			}
			got = append(got, shownHere(m, self))
		}
	}
	if !slices.Equal(want, got) {
		return fmt.Sprintf("%s\nin Teams:\n  %s\nin the window:\n  %s", k.id, strings.Join(want, "\n  "), strings.Join(got, "\n  "))
	}
	for _, th := range threads {
		got = nil
		raw, _ := json.Marshal(call("conversations.replies", "channel", k.ch, "ts", th.ts, "limit", "200")["messages"])
		var ms []slack.Message
		_ = json.Unmarshal(raw, &ms)
		for _, m := range ms {
			if m.TS != th.ts {
				got = append(got, shownHere(m, self))
			}
		}
		if !slices.Equal(th.want, got) {
			return fmt.Sprintf("%s, the thread %s\nin Teams:\n  %s\nhere:\n  %s", k.id, th.ts, strings.Join(th.want, "\n  "), strings.Join(got, "\n  "))
		}
	}
	return ""
}
