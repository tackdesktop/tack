package teams

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Calls. The app rings and shows who is calling, as a huddle; the call itself
// runs in a window of the sign-in browser, on Teams web: the same account,
// with camera, screen sharing and everything else Teams has.

const ringFor = 40 * time.Second // Teams' own ringing ends before this

// incoming is a call that is ringing.
type incoming struct {
	ID, Caller, Name, Thread, Subject string
	Group, Video                      bool
	Attach, Controller                string    // where to answer it
	at                                time.Time // when it rang
}

var errNotRing = errors.New("not an incoming call")

// ringOf reads the calls' socket: a notification is {evt, gp} with plain or
// {evt, cp} with compressed JSON, both in base64.
func ringOf(payload string) (incoming, error) {
	var e liveEvent
	if err := json.Unmarshal([]byte(payload), &e); err != nil {
		return incoming{}, err
	}
	var p struct {
		Evt    int `json:"evt"`
		GP, CP string
	}
	if e.Channel != "callback" || json.Unmarshal([]byte(e.Body), &p) != nil || p.Evt != 107 && p.Evt != 109 {
		return incoming{}, errNotRing
	}
	text := p.GP
	if text == "" {
		text = p.CP
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil {
		return incoming{}, err
	}
	if p.GP == "" {
		raw = inflate(raw)
	}
	var n struct {
		Call struct {
			From struct {
				ID   string `json:"id"`
				Name string `json:"displayName"`
			} `json:"from"`
			Links      map[string]any `json:"links"`
			Modalities []string       `json:"callModalities"`
		} `json:"callNotification"`
		Invitation struct {
			Multi      bool   `json:"isMultiParty"`
			Subject    string `json:"subject"`
			Controller string `json:"conversationController"`
		} `json:"conversationInvitation"`
		Group struct {
			Thread string `json:"threadId"`
		} `json:"groupChat"`
		Debug struct {
			CallID string `json:"callId"`
		} `json:"debugContent"`
	}
	if err := json.Unmarshal(raw, &n); err != nil {
		return incoming{}, err
	}
	in := incoming{ID: n.Debug.CallID, Caller: n.Call.From.ID, Name: n.Call.From.Name, Thread: n.Group.Thread, Subject: n.Invitation.Subject, Group: n.Invitation.Multi, Video: p.Evt == 109}
	in.Attach, _ = n.Call.Links["attach"].(string)
	in.Controller = n.Invitation.Controller
	if in.ID == "" {
		in.ID = in.Attach
	}
	for _, m := range n.Call.Modalities {
		in.Video = in.Video || m == "Video"
	}
	if in.ID == "" || in.Caller == "" {
		return in, errNotRing
	}
	return in, nil
}

func inflate(b []byte) []byte {
	const most = 8 << 20
	if r, err := zlib.NewReader(bytes.NewReader(b)); err == nil {
		if out, err := io.ReadAll(io.LimitReader(r, most)); err == nil {
			return out
		}
	}
	if r, err := gzip.NewReader(bytes.NewReader(b)); err == nil {
		if out, err := io.ReadAll(io.LimitReader(r, most)); err == nil {
			return out
		}
	}
	out, _ := io.ReadAll(io.LimitReader(flate.NewReader(bytes.NewReader(b)), most))
	return out
}

type ringing struct {
	mu   sync.Mutex
	ch   string // where it rings
	line *line  // nil: it is answered on Teams web
	id   string
	stop *time.Timer
}

// rung takes what the calls' socket brings. It must not block.
func (b *Bridge) rung(payload string) {
	var e liveEvent
	if json.Unmarshal([]byte(payload), &e) != nil {
		return
	}
	switch e.Channel {
	case "endpoint":
		b.lines.connected(e.Endpoint, strings.TrimRight(strings.TrimSuffix(e.Trouter, "/unifiedPresenceService"), "/")+"/")
		return
	case "status":
		if e.Kind == "disconnected" {
			b.lines.lost(e.Detail)
		}
		return
	}
	if reply, mine := b.callPush(e); mine {
		go func() {
			text, _ := json.Marshal(reply)
			ctx, cancel := context.WithTimeout(b.ctx, 5*time.Second)
			defer cancel()
			_ = b.remote.run(ctx, "resposta da chamada", "(() => { window."+callGlobal+".reply("+string(e.Request)+", 200, "+string(text)+"); return {results: [{status: 200, body: null}]}; })()", nil)
		}()
		return
	}
	in, err := ringOf(payload)
	if err != nil {
		if !errors.Is(err, errNotRing) {
			log.Printf("teams: chamada em formato inesperado: %v", err)
		}
		return
	}
	go b.ring(in)
}

func (b *Bridge) ring(in incoming) {
	ch, ok := "", false
	if in.Group && in.Thread != "" {
		conv, _, _ := strings.Cut(in.Thread, ";")
		if ch, ok = b.idOf(conv); !ok {
			ch, ok = b.begin(b.ctx, conv)
		}
	}
	b.meet(in.Caller, in.Name)
	from := b.userID(in.Caller)
	if !ok {
		ch, ok = b.directWith(from)
	}
	if !ok {
		log.Print("teams: chamada de alguém sem conversa aqui, abrindo no Teams web")
		b.openCall("https://teams.cloud.microsoft/")
		return
	}
	r := &b.ringing
	r.mu.Lock()
	if r.id == in.ID { // Teams rings each of the account's endpoints
		r.mu.Unlock()
		return
	}
	if r.stop != nil {
		r.stop.Stop()
	}
	r.ch, r.id, r.line = ch, in.ID, nil
	in.at = time.Now()
	r.stop = time.AfterFunc(ringFor, func() { b.rangOut(b.unring(in.ID), in, in.at) })
	r.mu.Unlock()
	log.Print("teams: chamada recebida")
	b.sess.World.OpenConv(ch)
	b.sess.World.Push(map[string]any{"type": "huddle_invite", "channel_id": ch, "call_id": in.ID, "sender_user_id": from, "team_id": b.sess.World.Team()})
	if in.Attach != "" && b.remote != nil && b.remote.write {
		l := b.newLine(ch)
		l.in = &in
		err := l.attach(b.ctx)
		if _, bad := plainSDP(l.offer.sdp, shapeOf(l.offer.sdp, false), false); err == nil && bad == nil {
			r.mu.Lock()
			here := r.id == in.ID && r.ch != ""
			if here {
				l.relaysSoon(b.ctx)
				r.line = l
			}
			r.mu.Unlock()
			if here {
				go l.ring(b.ctx)
				return
			}
		}
		l.close()
	}
	if b.WarmCall != nil { // Teams web takes seconds to load: it starts now
		b.WarmCall()
	}
}

// unring ends the ringing of call id, or of any when id is empty.
func (b *Bridge) unring(id string) (ch string) {
	r := &b.ringing
	r.mu.Lock()
	if r.id == "" || id != "" && r.id != id {
		r.mu.Unlock()
		return ""
	}
	ch = r.ch
	r.ch, r.line = "", nil
	if r.stop != nil {
		r.stop.Stop()
	}
	r.mu.Unlock()
	if ch != "" {
		b.sess.World.Push(map[string]any{"type": "huddle_invite_cancel", "channel_id": ch})
	}
	return ch
}

// directWith is the viewer's one-to-one conversation with user.
func (b *Bridge) directWith(user string) (string, bool) {
	b.umu.RLock()
	defer b.umu.RUnlock()
	for ch, who := range b.members {
		if strings.HasPrefix(ch, "D") && len(who) == 2 && (who[0] == user || who[1] == user) {
			return ch, true
		}
	}
	return "", false
}

// declined is the viewer's Decline on a ringing call.
func (b *Bridge) declined(ch string) {
	r := &b.ringing
	r.mu.Lock()
	l, id := r.line, r.id
	here := r.ch == ch
	r.mu.Unlock()
	if !here {
		return
	}
	b.unring(id)
	if l != nil {
		l.decline(b.ctx)
	}
}

// onCall is the viewer's Huddle button, or their answer to a ringing one.
func (b *Bridge) onCall(ch string) {
	b.mu.Lock()
	recent := time.Since(b.last[ch]) < 5*time.Second
	b.last[ch] = time.Now()
	b.mu.Unlock()
	if recent {
		return
	}
	b.ringing.mu.Lock()
	answer := b.ringing.ch != "" && b.ringing.ch == ch
	b.ringing.mu.Unlock()
	if answer {
		b.unring("")
		b.openCall("") // it rings there
		return
	}
	b.openCall(b.callURL(ch))
}

func (b *Bridge) openCall(u string) {
	if b.OpenCall != nil {
		b.OpenCall(u)
	}
}

// callURL is a meeting's own link, or a call to a conversation's people.
func (b *Bridge) callURL(ch string) string {
	u, on := b.underway(ch)
	b.umu.RLock()
	defer b.umu.RUnlock()
	if j := b.joins[ch]; j != "" {
		return j
	}
	if at := u.link(b.convs[ch]); on && at != "" {
		return at
	}
	var mails []string
	for _, id := range b.members[ch] {
		if u := b.users[id]; u.MRI != b.tenant.Self && u.Email != "" {
			mails = append(mails, u.Email)
		}
	}
	return "https://teams.microsoft.com/l/call/0/0?users=" + url.QueryEscape(strings.Join(mails, ","))
}

// ---- the window ----

// WebURL is a Teams link in the form Teams web opens by itself: as it comes,
// it leads to a page that offers the desktop app first.
func WebURL(u string) string {
	if rest, ok := strings.CutPrefix(u, "https://teams.microsoft.com/l/"); ok {
		return "https://teams.cloud.microsoft/_#/l/" + rest
	}
	if u == "" {
		return teamsURL
	}
	return u
}

// ErrNoWindow: the browser runs without windows. The viewer's own has them.
var ErrNoWindow = errors.New("teams: o navegador está sem janela")

// Call opens u on Teams web in a window of its own; an empty u is Teams web
// itself. hidden loads it without showing it: Call shows it later.
func (b *Browser) Call(ctx context.Context, u string, hidden bool) error {
	p, err := url.Parse(WebURL(u))
	if err != nil || p.Scheme != "https" || !teamsHost(p.Hostname()) {
		return errors.New("endereço de chamada recusado")
	}
	b.mu.Lock()
	target, windowed := b.callWin, b.windowed
	b.called = b.called || target != "" && !hidden
	b.mu.Unlock()
	if !windowed {
		return ErrNoWindow
	}
	if target != "" && hidden { // loaded already, and it stays out of sight
		return nil
	}
	if target != "" && u == "" { // there already
		if b.windowOf(ctx, target, "normal") == nil {
			return b.call(ctx, "", "Target.activateTarget", obj{"targetId": target}, nil)
		}
	}
	if target != "" { // one call at a time: the window is used again
		var at struct{ SessionID string }
		if b.call(ctx, "", "Target.attachToTarget", obj{"targetId": target, "flatten": true}, &at) == nil &&
			b.call(ctx, at.SessionID, "Page.navigate", obj{"url": p.String()}, nil) == nil && b.windowOf(ctx, target, "normal") == nil {
			return b.call(ctx, "", "Target.activateTarget", obj{"targetId": target}, nil)
		}
	}
	for _, origin := range []string{"https://teams.cloud.microsoft", "https://teams.microsoft.com"} {
		// asked for by the click on Huddle; macOS still asks for the browser
		_ = b.call(ctx, "", "Browser.grantPermissions", obj{"origin": origin, "permissions": []string{"audioCapture", "videoCapture", "displayCapture", "notifications"}}, nil)
	}
	arg := obj{"url": p.String(), "newWindow": true, "width": 1180, "height": 780}
	if hidden {
		arg["background"], arg["windowState"] = true, "minimized"
	}
	var made struct {
		TargetID string `json:"targetId"`
	}
	if err := b.create(ctx, arg, &made); err != nil {
		return err
	}
	b.mu.Lock()
	b.callWin, b.called = made.TargetID, !hidden
	b.mu.Unlock()
	if hidden {
		return nil
	}
	return b.call(ctx, "", "Target.activateTarget", obj{"targetId": made.TargetID}, nil)
}
