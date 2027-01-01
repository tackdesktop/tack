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
	"github.com/some-du6e/clack/internal/store"
)

// A Teams account that things happen to in any order, in it and here. After each of them
// what is unread here is what would be in Slack.

type utter struct {
	id   int64
	by   string
	me   bool // it mentions the viewer
	gone bool

	// a channel's post
	answers []*utter
	seen    int64 // how far its thread was read, wherever it was
	ch, chb int64 // what Teams has of that
	times   int
}

// unreadThread is whether there is news in the thread of one of the viewer's posts.
func (s *utter) unreadThread() bool {
	return slices.ContainsFunc(s.answers, func(x *utter) bool { return x.id > s.seen && x.by != me })
}

type talk struct {
	id, ch  string
	channel bool
	said    []*utter
	horizon int64
	mark    string // Teams' "mark as unread"
	read    int64  // how far the viewer read, wherever they did
}

func (t *talk) last() *utter {
	all := t.all()
	return all[len(all)-1]
}

// unread is what Slack would count: the others' messages after the last one read.
func (t *talk) unread() (n, mentions int) {
	for _, s := range t.said {
		if s.id <= t.read || s.gone || s.by == me {
			continue
		}
		n++
		if s.me || !t.channel {
			mentions++
		}
	}
	return n, mentions
}

const me = "8:orgid:me"

type madeUpTeams struct {
	mu    sync.Mutex
	talks []*talk
	clock int64

	threads int // read on their own
}

func (a *madeUpTeams) say(t *talk, by string, mention bool) *utter {
	a.clock += 7
	s := &utter{id: a.clock, by: by, me: mention}
	t.said = append(t.said, s)
	return s
}

// mine are the viewer's posts.
func (t *talk) mine() (out []*utter) {
	for _, s := range t.said {
		if s.by == me && !s.gone {
			out = append(out, s)
		}
	}
	return out
}

// all is every message of it, with those of its threads.
func (t *talk) all() []*utter {
	out := slices.Clone(t.said)
	for _, s := range t.said {
		out = append(out, s.answers...)
	}
	slices.SortFunc(out, func(x, y *utter) int { return int(x.id - y.id) })
	return out
}

func (t *talk) rootOf(s *utter) *utter {
	for _, r := range t.said {
		if slices.Contains(r.answers, s) {
			return r
		}
	}
	return nil
}

func (a *madeUpTeams) raw(t *talk, s *utter) obj {
	m := obj{"id": strconv.FormatInt(s.id, 10), "messagetype": "RichText/Html", "content": "<p>m" + strconv.FormatInt(s.id, 10) + "</p>", "from": "https://x/v1/users/ME/contacts/" + s.by,
		"conversationLink": "https://x/v1/users/ME/conversations/" + t.id, "properties": obj{}}
	if s.me {
		m["content"] = `<p><span itemscope itemtype="http://schema.skype.com/Mention" itemid="0">Alex</span> veja</p>`
		m["properties"] = obj{"mentions": `[{"itemid":0,"mri":"` + me + `","mentionType":"person","displayName":"Alex"}]`}
	}
	if r := t.rootOf(s); r != nil {
		root := strconv.FormatInt(r.id, 10)
		m["rootMessageId"], m["parentMessageId"] = root, root
		m["conversationLink"] = "https://x/v1/users/ME/conversations/" + t.id + ";messageid=" + root
	}
	if s.gone {
		m["content"], m["deletetime"] = "", s.id+1
		m["properties"] = obj{"deletetime": strconv.FormatInt(s.id+1, 10)}
	}
	return m
}

var (
	convRe = regexp.MustCompile(`/conversations/([^/?]+)(/messages|/properties|/rcmetadata|/getrcmetadata)(?:/([0-9]+))?(?:\?(.*))?$`)
	sizeRe = regexp.MustCompile(`pageSize=(\d+)`)
)

// answer is Teams, for what is asked of these conversations.
func (a *madeUpTeams) answer(method, u, body string, _ bool) (int, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := func(v any) (int, string) {
		raw, _ := json.Marshal(v)
		return http.StatusOK, string(raw)
	}
	if method == "GET" && strings.Contains(u, "/users/ME/conversations?view=") {
		list := []obj{}
		ts := slices.Clone(a.talks)
		slices.SortFunc(ts, func(x, y *talk) int { return int(y.last().id - x.last().id) })
		for _, t := range ts {
			h := strconv.FormatInt(t.horizon, 10)
			list = append(list, obj{"id": t.id, "lastMessage": a.raw(t, t.last()), "properties": obj{"consumptionhorizon": h + ";" + h + ";0", "consumptionHorizonBookmark": t.mark}})
		}
		return out(obj{"conversations": list})
	}
	m := convRe.FindStringSubmatch(u)
	if m == nil {
		return 0, ""
	}
	conv, thread, _ := strings.Cut(m[1], ";messageid=")
	i := slices.IndexFunc(a.talks, func(t *talk) bool { return t.id == conv })
	if i < 0 {
		return 0, ""
	}
	t := a.talks[i]
	switch {
	case m[2] == "/getrcmetadata":
		list := []obj{}
		for _, s := range t.said {
			if strings.Contains(body, strconv.FormatInt(s.id, 10)) && (s.ch != 0 || s.chb != 0) {
				list = append(list, obj{"rootMessageId": s.id, "rcMetadata": obj{"ch": s.ch, "chb": s.chb, "chbv": s.times}})
			}
		}
		return out(obj{"rcMetadataList": list})
	case m[2] == "/rcmetadata":
		i := slices.IndexFunc(t.said, func(s *utter) bool { return strconv.FormatInt(s.id, 10) == m[3] })
		in := map[string]int64{}
		if err := json.Unmarshal([]byte(body), &in); err != nil || i < 0 {
			return http.StatusNotFound, "null"
		}
		if v, ok := in["ch"]; ok {
			t.said[i].ch = v
		}
		if v, ok := in["chb"]; ok {
			t.said[i].chb, t.said[i].times = v, t.said[i].times+1
		}
		return out(nil)
	case method == "GET" && m[3] != "":
		for _, s := range t.all() {
			if strconv.FormatInt(s.id, 10) == m[3] {
				return out(a.raw(t, s))
			}
		}
		return http.StatusNotFound, "null"
	case method == "GET":
		size := 20
		if n := sizeRe.FindStringSubmatch(u); n != nil {
			size, _ = strconv.Atoi(n[1])
		}
		ms := []obj{}
		if thread != "" {
			a.threads++
			for _, s := range slices.Backward(t.all()) {
				if r := t.rootOf(s); strconv.FormatInt(s.id, 10) == thread || r != nil && strconv.FormatInt(r.id, 10) == thread {
					ms = append(ms, a.raw(t, s))
				}
			}
			return out(obj{"messages": ms})
		}
		for all := t.all(); len(all) > 0 && len(ms) < size; all = all[:len(all)-1] {
			ms = append(ms, a.raw(t, all[len(all)-1]))
		}
		return out(obj{"messages": ms})
	case method == "PUT" && m[4] == "name=consumptionhorizon":
		var in struct {
			Horizon string `json:"consumptionhorizon"`
		}
		_ = json.Unmarshal([]byte(body), &in)
		h, _, _ := strings.Cut(in.Horizon, ";")
		t.horizon, _ = strconv.ParseInt(h, 10, 64)
		return out(nil)
	case method == "PUT" && m[4] == "name="+bookmark:
		var in map[string]string
		_ = json.Unmarshal([]byte(body), &in)
		t.mark = in[bookmark]
		return out(nil)
	}
	return 0, ""
}

// readThere is the viewer reading up to the last message, in Teams.
func (t *talk) readThere() {
	t.horizon, t.read = t.last().id, t.last().id
	if _, back := marked(t.mark); back {
		t.mark = cleared()
	}
}

func TestCountsModel(t *testing.T) {
	rounds, turns := 6, 40
	if n, err := strconv.Atoi(os.Getenv("TACK_COUNTS_ROUNDS")); err == nil {
		rounds = n
	}
	from, _ := strconv.Atoi(os.Getenv("TACK_COUNTS_FROM"))
	for seed := int64(from); seed < int64(from+rounds); seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { countsModel(t, rand.New(rand.NewSource(seed)), turns) })
	}
}

func countsModel(t *testing.T, r *rand.Rand, turns int) {
	b, p, call := serveRemoteAs(t, true)
	a := &madeUpTeams{clock: time.Now().UnixMilli()}
	for _, id := range []string{chatID, "19:m@thread.v2", "19:t@thread.tacv2"} {
		k := &talk{id: id, ch: b.byConv[id], channel: strings.HasSuffix(id, "tacv2")}
		a.talks = append(a.talks, k)
		a.say(k, "8:orgid:ana", false)
		k.readThere()
	}
	p.mu.Lock()
	p.hook = a.answer
	p.mu.Unlock()
	c, err := b.Session().NewClient()
	if err != nil {
		t.Fatal(err)
	}
	svc := core.New(c, store.New(t.TempDir()))
	t.Cleanup(svc.Shutdown)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := svc.Boot(ctx); err != nil {
		t.Fatal(err)
	}
	svc.NotSlack = true
	svc.SetRealtime(true)
	eventually(t, "no socket", func() bool { return b.Session().FS.Sockets() > 0 })
	go b.drain(ctx)
	for _, k := range a.talks {
		call("conversations.history", "channel", k.ch)
	}
	if err := b.poll(ctx, false); err != nil {
		t.Fatal(err)
	}
	for _, k := range a.talks { // as the window has them before anything can be marked there
		if _, err := svc.Refresh(ctx, k.ch); err != nil {
			t.Fatal(err)
		}
	}
	var did []string
	note := func(f string, args ...any) { did = append(did, fmt.Sprintf(f, args...)) }
	for range turns {
		for range 1 + r.Intn(3) { // what happens before Tack hears of any of it
			a.mu.Lock()
			k := a.talks[r.Intn(len(a.talks))]
			name := map[bool]string{true: "channel", false: k.id[3:7]}[k.channel]
			if k.channel && len(k.mine()) > 0 && r.Intn(2) == 0 {
				a.inThread(t, ctx, b, svc, r, k, note)
				a.mu.Unlock()
				time.Sleep(2 * time.Millisecond)
				continue
			}
			switch n := r.Intn(13); {
			case n < 5:
				s := a.say(k, "8:orgid:ana", r.Intn(3) == 0)
				note("%s: ana says %d, mention %v", name, s.id, s.me)
			case n == 5: // from the phone
				s := a.say(k, me, false)
				k.readThere()
				note("%s: the viewer says %d in Teams", name, s.id)
			case n < 8:
				k.readThere()
				note("%s: read in Teams up to %d", name, k.read)
			case n == 8: // left unread in Teams
				s := k.said[len(k.said)-1-r.Intn(min(3, len(k.said)))]
				if s.by == me || s.gone {
					break
				}
				k.mark, k.read = fmt.Sprintf("%d;%d;%d", s.id-1, time.Now().UnixMilli(), s.id), s.id-1
				note("%s: left unread in Teams from %d", name, s.id)
			case n == 9:
				s := k.said[len(k.said)-1-r.Intn(min(3, len(k.said)))]
				if s.by != me && !s.gone {
					s.gone = true
					note("%s: ana takes back %d", name, s.id)
					go b.pushed(`{"channel":"event","eventKind":"message_update","conversationId":"` + k.id + `","messageId":"` + strconv.FormatInt(s.id, 10) + `"}`)
				}
			case n == 10: // left unread here
				s := k.said[len(k.said)-1-r.Intn(min(3, len(k.said)))]
				ts, _ := slackTS(strconv.FormatInt(s.id, 10))
				if last, _ := slackTS(strconv.FormatInt(k.last().id, 10)); s.by == me || s.gone || !b.sess.World.Has(k.ch, ts) || !b.sess.World.Has(k.ch, last) {
					break
				}
				k.read = s.id - 1
				a.mu.Unlock()
				if _, err := svc.MarkUnread(ctx, k.ch, ts); err != nil {
					t.Fatal(err)
				}
				a.mu.Lock()
				note("%s: left unread here from %d", name, s.id)
			default:
				s := k.said[len(k.said)-1]
				ts, _ := slackTS(strconv.FormatInt(s.id, 10))
				if !b.sess.World.Has(k.ch, ts) { // it isn't on the screen
					break
				}
				k.read = s.id
				a.mu.Unlock()
				if _, err := svc.Mark(ctx, k.ch, ts); err != nil {
					t.Fatal(err)
				}
				a.mu.Lock()
				note("%s: read here up to %d", name, s.id)
			}
			a.mu.Unlock()
			time.Sleep(2 * time.Millisecond) // what was done last is told by its time
		}
		if r.Intn(2) == 0 {
			if err := b.poll(ctx, true); err != nil {
				t.Fatal(err)
			}
		} else { // told of at once, and the list a little later
			for _, k := range a.talks {
				b.pushed(`{"channel":"event","eventKind":"new_message","conversationId":"` + k.id + `"}`)
			}
			time.Sleep(20 * time.Millisecond)
			if err := b.poll(ctx, false); err != nil {
				t.Fatal(err)
			}
		}
		if err := b.threadsAsThere(ctx, time.Now(), false); err != nil {
			t.Fatal(err)
		}
		why := ""
		for end := time.Now().Add(2 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			if why = a.differs(b, svc, call); why == "" || time.Now().After(end) {
				break
			}
			select {
			case <-b.wake: // what Follow does then
				if err := b.poll(ctx, false); err != nil {
					t.Fatal(err)
				}
			default:
			}
		}
		if why != "" {
			t.Fatalf("%s\nafter:\n%s", why, strings.Join(did[max(0, len(did)-14):], "\n"))
		}
	}
	if a.threads > 0 { // every post is known, or comes with its answers
		t.Errorf("%d threads were read on their own", a.threads)
	}
}

// inThread is something that happens in the thread of one of the viewer's posts.
func (a *madeUpTeams) inThread(t *testing.T, ctx context.Context, b *Bridge, svc *core.App, r *rand.Rand, k *talk, note func(string, ...any)) {
	mine := k.mine()
	s := mine[r.Intn(len(mine))]
	a.clock += 7
	n := r.Intn(6)
	if n < 2 || len(s.answers) == 0 {
		s.answers = append(s.answers, &utter{id: a.clock, by: "8:orgid:ana", me: r.Intn(3) == 0})
		note("thread %d: ana answers %d, mention %v", s.id, a.clock, s.answers[len(s.answers)-1].me)
		return
	}
	x := s.answers[len(s.answers)-1-r.Intn(min(2, len(s.answers)))]
	switch n {
	case 2: // from the phone, which reads it too
		s.answers = append(s.answers, &utter{id: a.clock, by: me})
		s.seen, s.ch, s.chb = a.clock, a.clock, 0
		note("thread %d: the viewer answers %d in Teams", s.id, a.clock)
	case 3:
		x = s.answers[len(s.answers)-1]
		s.seen, s.ch, s.chb = x.id, x.id, 0
		note("thread %d: read in Teams up to %d", s.id, x.id)
	case 4:
		if x.by != me {
			s.seen, s.chb, s.times = x.id-1, x.id-1, s.times+1
			note("thread %d: left unread in Teams from %d", s.id, x.id)
		}
	case 5:
		x = s.answers[len(s.answers)-1]
		ts, _ := slackTS(strconv.FormatInt(x.id, 10))
		root, _ := slackTS(strconv.FormatInt(s.id, 10))
		if !b.sess.World.Has(k.ch, ts) {
			return
		}
		s.seen = x.id
		a.mu.Unlock()
		err := svc.MarkThread(ctx, k.ch, root, ts)
		a.mu.Lock()
		if err != nil {
			t.Fatal(err)
		}
		note("thread %d: read here up to %d", s.id, x.id)
	}
}

// differs says what is counted wrong here.
func (a *madeUpTeams) differs(b *Bridge, svc *core.App, call func(string, ...string) map[string]any) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	counts := map[string]map[string]any{}
	all := call("client.counts")
	for _, kind := range []string{"channels", "ims", "mpims"} {
		for _, x := range all[kind].([]any) {
			c := x.(map[string]any)
			counts[c["id"].(string)] = c
		}
	}
	news, named, inChannel := []int64{}, 0, 0
	for _, k := range a.talks {
		for _, s := range k.mine() {
			if k.channel && s.unreadThread() {
				news = append(news, s.id)
			}
			for _, x := range s.answers {
				if x.me && x.id > s.seen {
					named++
				}
			}
		}
		if _, n := k.unread(); k.channel {
			inChannel += n
		}
	}
	if b := all["channel_badges"].(map[string]any); int(b["thread_mentions"].(float64)) != named || int(b["channels"].(float64)) != inChannel {
		return fmt.Sprintf("Activity: %v; mentions unread are %d in the channel and %d in threads", b, inChannel, named)
	}
	if th := all["threads"].(map[string]any); int(th["unread_count"].(float64)) != len(news) || svc.ThreadsState().Unread != (len(news) > 0) || svc.ThreadsState().Mentions != named {
		more := ""
		for _, k := range a.talks {
			for _, s := range k.mine() {
				if slices.Contains(news, s.id) {
					root, _ := slackTS(strconv.FormatInt(s.id, 10))
					m, has := b.sess.World.Message(k.ch, root)
					more += fmt.Sprintf("\n%s here %v, %d answers, %q", root, has, m.ReplyCount, m.LastRead)
					for _, x := range s.answers {
						ts, _ := slackTS(strconv.FormatInt(x.id, 10))
						more += fmt.Sprintf(" %s %v", ts, b.sess.World.Has(k.ch, ts))
					}
				}
			}
		}
		return fmt.Sprintf("threads: the service says %v and the window %+v; with news are %v%s", th, svc.ThreadsState(), news, more)
	}
	for _, k := range a.talks {
		n, mentions := k.unread()
		c := counts[k.ch]
		got, _ := c["mention_count"].(float64)
		if c["has_unreads"] != (n > 0) || int(got) != mentions {
			return fmt.Sprintf("%s: the service says unread %v, mentions %v; they are %d and %d (read to %v, and it is %d)", k.id, c["has_unreads"], got, n, mentions, c["last_read"], k.read)
		}
		if e := svc.Count(k.ch); e.Unread != (n > 0) || e.Mentions != mentions {
			return fmt.Sprintf("%s: the window says %+v; they are %d and %d", k.id, e, n, mentions)
		}
		there := k.horizon
		if until, back := marked(k.mark); back {
			there, _ = strconv.ParseInt(until, 10, 64)
		}
		if got, _ := (&talk{said: k.said, channel: k.channel, read: there}).unread(); got != n {
			return fmt.Sprintf("%s: in Teams %d are unread, and they are %d (horizon %d, mark %q)", k.id, got, n, k.horizon, k.mark)
		}
	}
	return ""
}
