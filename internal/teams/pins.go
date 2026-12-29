package teams

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/some-du6e/clack/internal/demo"
)

// The paths are the ones rusty-teams uses (MIT, crates/chatsvc/src/pins).
//
// A chat keeps what is pinned in a list of its own, its pin bar: the mark on
// a message ("pinned") isn't put there by a pin, nor always taken out. A
// channel marks its posts, and lists them too.

const (
	pinsNotice = "ThreadActivity/PinnedItemsUpdate"
	maxPins    = 40 // read of a conversation, the newest
)

// pins are what is known of a conversation's pins.
type pins struct {
	mu     sync.Mutex // one read at a time
	read   bool
	parent map[string]string // a message's folder in the pin bar, "" for none
}

type pin struct {
	id, parent string
	at         int64 // ms
	raw        *rawMessage
}

type pinItem struct {
	Type     string    `json:"type"`
	ID       string    `json:"pinBarItemId"`
	Children []pinItem `json:"children"`
	Message  struct {
		ID string  `json:"messageId"`
		At flexInt `json:"pinnedDateTime"`
	} `json:"pinnedMessageProperties"`
}

func (r *Remote) pinbar(conv string) string {
	return r.csa + "/api/v1/chats/" + url.PathEscape(conv) + "/pinbar"
}

func (r *Remote) channelAPI(team, conv string) string {
	return r.csa + "/api/v1/teams/" + url.PathEscape(team) + "/channels/" + url.PathEscape(conv)
}

// chatPins are a chat's pinned messages, the newest pin first.
func (r *Remote) chatPins(ctx context.Context, conv string) ([]pin, error) {
	var bar pinItem
	if err := r.do(ctx, "fixados", http.MethodGet, audCSA, r.pinbar(conv), nil, &bar); err != nil {
		return nil, err
	}
	var out []pin
	var walk func(items []pinItem, parent string)
	walk = func(items []pinItem, parent string) {
		for _, it := range items {
			switch it.Type {
			case "folder":
				if parent == "" { // it has no folders within folders
					walk(it.Children, it.ID)
				}
			case "pinmsg":
				if it.ID == "" {
					it.ID = it.Message.ID
				}
				out = append(out, pin{id: it.ID, parent: parent, at: int64(it.Message.At)})
			}
		}
	}
	walk(bar.Children, "")
	slices.SortStableFunc(out, func(a, b pin) int { return int(max(-1, min(1, b.at-a.at))) })
	return out, nil
}

// channelPins are a channel's pinned posts.
func (r *Remote) channelPins(ctx context.Context, team, conv string) ([]pin, error) {
	var res struct {
		Messages []rawMessage `json:"messages"`
	}
	if err := r.do(ctx, "fixados", http.MethodGet, audCSA, r.channelAPI(team, conv)+"/pins?pageSize=20", nil, &res); err != nil {
		return nil, err
	}
	var out []pin
	for i, m := range res.Messages {
		at, _ := m.pinned()
		out = append(out, pin{id: m.ID, at: at, raw: &res.Messages[i]})
	}
	return out, nil
}

// pinned is when a message's own mark says it was pinned, in ms, and who by.
func (m rawMessage) pinned() (at int64, by string) {
	var mark struct {
		Time flexInt `json:"pinnedTime"`
		By   string  `json:"creatorId"`
	}
	if raw := m.Properties["pinned"]; raw != nil {
		inner(raw, &mark)
	}
	return int64(mark.Time), mark.By
}

// teamOf is the team a channel belongs to.
func (b *Bridge) teamOf(ch string) string {
	b.umu.RLock()
	defer b.umu.RUnlock()
	if c, ok := b.chans[ch]; ok && c.team < len(b.tenant.Teams) {
		return b.tenant.Teams[c.team].ID
	}
	return ""
}

// repin reads ch's pins anew. notice says who changed them, but not which.
func (b *Bridge) repin(ch string, notice rawMessage) {
	var said struct {
		User string `json:"userId"`
	}
	_ = json.Unmarshal([]byte(notice.Content), &said)
	b.pinsOf(ch, true, said.User)
}

// showPins makes sure ch's pins were read.
func (b *Bridge) showPins(ch string) { b.pinsOf(ch, false, "") }

func (b *Bridge) pinsOf(ch string, again bool, by string) {
	conv, ok := b.convOf(ch)
	if !ok || conv == notesID || b.remote == nil {
		return
	}
	st := &b.state(ch).pins
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.read && !again {
		return
	}
	if err := b.readPins(ch, conv, by, st); err != nil {
		log.Printf("teams: %v", err)
	}
}

// readPins tells the workspace what ch has pinned. st.mu is held.
func (b *Bridge) readPins(ch, conv, by string, st *pins) error {
	ctx, cancel := context.WithTimeout(b.ctx, 30*time.Second)
	defer cancel()
	if err := b.remote.wait(ctx); err != nil {
		return err
	}
	var list []pin
	var err error
	if strings.HasPrefix(ch, "C") {
		list, err = b.remote.channelPins(ctx, b.teamOf(ch), conv)
	} else {
		list, err = b.remote.chatPins(ctx, conv)
	}
	if err != nil {
		return err
	}
	fresh := func(p pin) bool { _, had := st.parent[p.id]; return !had }
	if !st.read || len(slices.DeleteFunc(slices.Clone(list), func(p pin) bool { return !fresh(p) })) != 1 {
		by = "" // which of them it was isn't known
	}
	parent := map[string]string{}
	var out []demo.Pin
	for i, p := range list {
		parent[p.id] = p.parent
		ts, err := slackTS(p.id)
		if err != nil || i >= maxPins {
			continue
		}
		d := demo.Pin{TS: ts, At: p.at / 1000}
		if !b.sess.World.Has(ch, ts) { // further back than what is loaded
			if p.raw == nil {
				m, err := b.remote.one(ctx, conv, p.id)
				if isStatus(err, 404) {
					continue
				}
				if err != nil {
					return err
				}
				p.raw = &m
			}
			m, root, deleted, ok := b.translate(*p.raw)
			if deleted || !ok {
				continue
			}
			m.ThreadTS = root
			d.Message = &m
		}
		who := ""
		if strings.HasPrefix(ch, "C") {
			_, who = p.raw.pinned()
		} else if fresh(p) {
			who = by
		}
		if strings.HasPrefix(who, "8:") {
			d.By = b.userID(who)
		}
		out = append(out, d)
	}
	st.read, st.parent = true, parent
	b.sess.World.SetPins(ch, out)
	return nil
}

// Pin puts a message at the top of a chat or a channel, or takes it out.
func (b *Bridge) Pin(ch, ts string, on bool) error {
	conv, ok := b.convOf(ch)
	if !ok || conv == notesID || b.isHuddleRow(ch, ts) {
		return logged(errNotHere)
	}
	id := teamsID(ts)
	ctx, cancel := b.writing()
	defer cancel()
	method := http.MethodPost
	if !on {
		method = http.MethodDelete
	}
	if strings.HasPrefix(ch, "C") {
		m, known := b.sess.World.Message(ch, ts)
		team := b.teamOf(ch)
		if team == "" || known && m.ThreadTS != "" && m.ThreadTS != ts { // Teams pins a channel's posts, not the replies
			return logged(errNotHere)
		}
		return logged(b.remote.do(ctx, "fixar", method, audCSA, b.remote.channelAPI(team, conv)+"/posts/"+url.PathEscape(id)+"/pin", nil, nil))
	}
	body := obj{"pinbarId": conv, "pinbarItemType": "pinmsg", "pinbarItemId": id, "pinbarParentItemId": "", "pinbarOperation": "add",
		"pinnedMessageProperties": obj{"messageId": id, "rootMessageId": id}}
	if on {
		body["pinbarItemPosition"] = 0
	} else {
		b.showPins(ch)
		st := &b.state(ch).pins
		st.mu.Lock()
		body["pinbarParentItemId"], body["pinbarOperation"] = st.parent[id], "remove"
		st.mu.Unlock()
	}
	return logged(b.remote.do(ctx, "fixar", method, audCSA, b.remote.pinbar(conv), body, nil))
}

var (
	pinbarPath  = regexp.MustCompile(`^/api/csa/[a-z0-9-]+/api/v1/chats/([^/]+)/pinbar$`)
	postPinPath = regexp.MustCompile(`^/api/csa/[a-z0-9-]+/api/v1/teams/[^/]+/channels/([^/]+)/posts/[0-9]+/pin$`)
)

// allowedPins is the rule for pinning: in a chat or a channel, and nothing
// else of theirs. known is whether u is about pins at all.
func (r *Remote) allowedPins(method string, u *url.URL) (ok, known bool) {
	p := pinbarPath.FindStringSubmatch(u.EscapedPath())
	if p == nil {
		p = postPinPath.FindStringSubmatch(u.EscapedPath())
	}
	if p == nil {
		return false, false
	}
	conv, err := url.PathUnescape(p[1])
	return err == nil && (method == http.MethodPost || method == http.MethodDelete) && u.RawQuery == "" && strings.HasPrefix(conv, "19:") && !strings.Contains(conv, "/") && (r.only == "" || conv == r.only), true
}
