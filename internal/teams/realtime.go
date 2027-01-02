package teams

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	rustyteams "github.com/some-du6e/clack/third_party/rusty-teams"
)

// Teams pushes what happens through a socket ("Trouter"). A script in the
// signed-in page holds it, with a token that stays there, and tells the
// bridge where something changed; the bridge then reads it. Follow's polling
// is the fallback, and catches what a dropped socket missed.

const (
	liveBinding = "__chatsvcRealtime" // trouter.js's own names
	liveGlobal  = "__chatsvcTrouter"
	callBinding = "__chatsvcCalls"
	callGlobal  = "__chatsvcTrouterCalls"
	liveEnsure  = 2 * time.Minute  // how often the script gets a fresh token
	liveDown    = 15 * time.Second // and when its socket is still down
	idleAfter   = 5 * time.Minute  // without the viewer: away, as in Teams
)

// pushes is a page that can call back (Browser).
type pushes interface {
	listen(ctx context.Context, binding string, fn func(payload string)) error
}

type live struct {
	mu         sync.Mutex
	up         bool
	endpoint   string // this socket's id, once it is registered
	trouter    string
	subbed     map[string]bool     // whose presence is pushed
	changed    map[string]bool     // conversations to read
	edits      map[string][]string // and which of their messages changed
	sending    map[string]int      // the viewer's messages on their way
	sentAt     map[string]time.Time
	touched    time.Time // the viewer's last sign of life
	active     bool
	fell       time.Time // when the socket went down
	forgot     bool      // it was down for so long that Teams forgot this device
	device     device
	kick       chan struct{}
	again      chan struct{} // the page is a new one, or the computer woke up
	woke       bool          // the socket may be dead without saying so
	refiling   bool          // the sections are about to be read again
	filedAt    time.Time     // when they were last read
	relisting  bool          // and so are the teams' channels
	replanning bool          // and what is scheduled
}

func newLive() *live {
	return &live{subbed: map[string]bool{}, changed: map[string]bool{}, edits: map[string][]string{}, sending: map[string]int{}, sentAt: map[string]time.Time{}, touched: time.Now(), filedAt: time.Now(), kick: make(chan struct{}, 1), again: make(chan struct{}, 1)}
}

// Reconnected starts over with a new page: nothing of the old one's is there.
func (b *Bridge) Reconnected() {
	b.lines.lost("com a página")
	b.live.mu.Lock()
	b.live.up = false
	b.live.mu.Unlock()
	b.mu.Lock()
	b.behind = true
	b.mu.Unlock()
	for _, c := range []chan struct{}{b.wake, b.live.again} {
		select {
		case c <- struct{}{}:
		default:
		}
	}
	b.huddlesAgain()
}

// Woke is the computer back from sleep, or on another network. The socket may
// be dead without saying so, and the script's token is as old as the sleep:
// left alone it was up to two minutes without realtime.
func (b *Bridge) Woke() {
	b.live.mu.Lock()
	b.live.woke = true
	b.live.mu.Unlock()
	b.live.retry()
	b.hurry()
	b.huddlesAgain()
}

// hurry has Follow look at Teams now.
func (b *Bridge) hurry() {
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

// Awake has something when there is a reason to try again now: the network
// changed, the viewer asked, or they came back to the window. It is Follow's,
// and of who connects before Follow starts.
func (b *Bridge) Awake() <-chan struct{} { return b.wake }

// SignInAsked has something once the viewer asks, from now on, for the sign-in
// window and it is up.
func (b *Bridge) SignInAsked() <-chan struct{} {
	select {
	case <-b.signInUp: // the second of two clicks, for the window they closed since
	default:
	}
	return b.signInUp
}

// proveLive asks the page's sockets for a sign of life after a sleep: one that
// gives none in seconds is dropped, and opened again.
func (b *Bridge) proveLive(ctx context.Context) error {
	b.live.mu.Lock()
	woke := b.live.woke
	b.live.woke = false
	b.live.mu.Unlock()
	if !woke {
		return nil
	}
	return b.remote.run(ctx, "tempo real", `(() => {
		for (const s of [window.`+liveGlobal+`, window.`+callGlobal+`]) if (s && s.confirmAlive) s.confirmAlive();
		return {results: [{status: 200, body: null}]};
	})()`, nil)
}

// Lost tells the viewer that what is on screen may be old.
func (b *Bridge) Lost() {
	b.notice(tr("Perdi a conexão com o Teams e sigo tentando voltar. O que você vê pode estar desatualizado."))
}

// SignInLater says that the sign-in window, which was closed, comes back.
func (b *Bridge) SignInLater() {
	b.notice(tr("O Teams pede que você entre de novo. A janela de login volta em 10 minutos, ou quando você abrir o Tack outra vez."))
}

func (b *Bridge) notice(text string) {
	ch, ok := b.idOf(notesID)
	if !ok {
		return
	}
	ts := fmt.Sprintf("%d.000000", time.Now().Unix())
	b.sess.World.Push(map[string]any{"type": "desktop_notification", "title": "Tack", "subtitle": "",
		"content": text,
		"msg":     ts, "ts": ts, "channel": ch, "user": b.userID(b.tenant.Self), "is_channel_invite": true})
}

func (l *live) isUp() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.up
}

// retry has Realtime hand the page's script a fresh token now.
func (l *live) retry() {
	select {
	case l.again <- struct{}{}:
	default:
	}
}

func (l *live) poke() {
	select {
	case l.kick <- struct{}{}:
	default:
	}
}

type liveEvent struct {
	Channel      string `json:"channel"` // status, endpoint, event, presence, callback
	Kind         string `json:"kind"`
	Detail       string `json:"detail"`
	EventKind    string `json:"eventKind"`
	Resource     string `json:"resourceType"`
	Conversation string `json:"conversationId"`
	Message      string `json:"messageId"`
	Typing       string `json:"typing"`
	SenderID     string `json:"senderId"`
	Endpoint     string `json:"endpointId"`
	Trouter      string `json:"trouterUri"`
	Entries      []struct {
		MRI          string `json:"mri"`
		Availability string `json:"availability"`
		Activity     string `json:"activity"`
	} `json:"entries"`
	Request  json.RawMessage `json:"requestId"`
	Path     string          `json:"path"`
	Body     string          `json:"body"`
	Encoding string          `json:"contentEncoding"`
}

// Realtime keeps the socket up until ctx ends.
func (b *Bridge) Realtime(ctx context.Context) {
	p, ok := b.remote.page.(pushes)
	if !ok {
		return
	}
	go b.drain(ctx)
	failed, tries := false, 0
	for {
		err := p.listen(ctx, liveBinding, b.pushed)
		if err == nil {
			_, err = b.remote.ensureLive(ctx, b.present(), false)
		}
		if err == nil {
			if err = p.listen(ctx, callBinding, b.rung); err == nil {
				_, err = b.remote.ensureLive(ctx, false, true)
			}
		}
		if err != nil && ctx.Err() == nil && !failed {
			log.Printf("teams: tempo real: %v (sigo consultando)", err)
		}
		if err == nil {
			err = b.proveLive(ctx)
		}
		failed = err != nil
		wait := liveEnsure
		if failed {
			b.live.mu.Lock()
			b.live.up = false
			b.live.mu.Unlock()
			wait = min(2*time.Second<<min(tries, 4), 30*time.Second) // a page that just opened answers in a moment
			tries++
		} else {
			tries = 0
		}
		select {
		case <-ctx.Done():
			return
		case <-b.live.again:
			tries = 0
		case <-time.After(wait):
		}
		b.presence(ctx)
	}
}

var trouterHost = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)*\.trouter\.teams\.microsoft\.com$`)

// ensureLive starts the page's script, or hands it a fresh token. how is what
// it says of its socket: ready, or on its way (connecting, waiting).
func (r *Remote) ensureLive(ctx context.Context, active, calls bool) (how string, err error) {
	args, _ := json.Marshal(obj{"requests": []any{obj{"url": "https://teams.cloud.microsoft/clack-token", "method": "GET", "headers": obj{}}},
		"resource": audIC3, "scope": "Teams.AccessAsUser.All", "marginMs": 300000, "concurrency": 1, "maxBytes": 1 << 20, "forceRefresh": false, "nestedApp": nil, "tenant": nil, "expectedUser": nil})
	host := r.trouter
	if host == "" {
		host = "go-eu.trouter.teams.microsoft.com"
	}
	state := "inactive"
	if active {
		state = "active"
	}
	global := liveGlobal
	if calls {
		global = callGlobal
	}
	conf, _ := json.Marshal(obj{"host": host, "registrar": r.registrar, "activity": state})
	// fetch.js finds the token and would send it with a request: that one
	// request is answered here instead, and the token stays in this scope
	expr := `(async () => {
		let token = '';
		const real = window.fetch.bind(window);
		const answer = await (async (fetch) => (` + rustyteams.Fetch() + `)(` + string(args) + `))(async (url, options) => {
			if (String(url) !== 'https://teams.cloud.microsoft/clack-token') return real(url, options);
			token = String(((options || {}).headers || {}).Authorization || '').replace(/^Bearer /, '');
			return new Response('{}', {status: 200, headers: {'Content-Type': 'application/json'}});
		});
		if (!token) return {noToken: true, refreshError: answer.refreshError || ''};
		` + rustyteams.Trouter(calls) + `
		if (!window.` + global + `) return {results: [{status: 500, body: null}]};
		return {results: [{status: 200, body: window.` + global + `.ensure({token, ...` + string(conf) + `})}]};
	})()`
	err = r.run(ctx, "tempo real", expr, &how)
	return how, err
}

func (r *Remote) setLiveHosts(gtms map[string]any) {
	if v, _ := gtms["calling_trouterUrl"].(string); v != "" {
		if u, err := url.Parse(v); err == nil && trouterHost.MatchString(u.Host) {
			r.trouter = u.Host
		}
	}
	r.registrar, _ = gtms["calling_registrarUrl"].(string)
}

// pushed takes one of the script's calls. It must not block: it runs where
// the browser's answers are read.
func (b *Bridge) pushed(payload string) {
	var e liveEvent
	if json.Unmarshal([]byte(payload), &e) != nil {
		return
	}
	l := b.live
	switch e.Channel {
	case "status":
		l.mu.Lock()
		was := l.up
		l.up = e.Kind == "connected"
		now := l.up
		switch {
		case was && !now:
			l.fell = time.Now()
		case now && !was && !l.fell.IsZero() && time.Since(l.fell) > deviceGone:
			l.forgot = true
		}
		l.mu.Unlock()
		if now && !was {
			go b.tellDevice()
		}
		if was != now {
			log.Printf("teams: tempo real %s %s", map[bool]string{true: "ligado", false: "caiu"}[now], e.Detail)
		}
		if was && !now { // the script tries by itself; still down, its token may be what doesn't serve
			time.AfterFunc(liveDown, func() {
				if !l.isUp() {
					l.retry()
				}
			})
		}
		if e.Kind != "connected" || !was { // what came meanwhile
			select {
			case b.wake <- struct{}{}:
			default:
			}
		}
	case "endpoint":
		l.mu.Lock()
		if l.endpoint != e.Endpoint || l.trouter != e.Trouter {
			l.endpoint, l.trouter, l.subbed = e.Endpoint, e.Trouter, map[string]bool{}
		}
		l.mu.Unlock()
		l.poke()
	case "presence":
		go func() {
			for _, p := range e.Entries {
				if p.MRI == b.tenant.Self { // more of it changed than this says
					b.readOwn(b.ctx)
					continue
				}
				b.setPresence(p.MRI, mergePresence(p.Availability, p.Activity), p.Availability == "DoNotDisturb")
			}
		}()
	case "event":
		switch e.EventKind {
		case "typing":
			if ch, ok := b.idOf(e.Conversation); ok && e.Typing == "start" && e.SenderID != "" {
				if mri := "8:orgid:" + e.SenderID; mri != b.tenant.Self {
					go b.sess.World.Typing(ch, b.userID(mri))
				}
			}
		case "new_message", "message_update", "thread_activity", "pins_changed", "thread_update":
			if e.Conversation == "" {
				return
			}
			l.mu.Lock()
			l.changed[e.Conversation] = true
			if ids := l.edits[e.Conversation]; e.EventKind == "message_update" && e.Message != "" && len(ids) < maxEdits && !slices.Contains(ids, e.Message) {
				l.edits[e.Conversation] = append(ids, e.Message)
			}
			l.mu.Unlock()
			l.poke()
			if e.EventKind == "thread_update" {
				b.lookForHuddle(e.Conversation)
			}
		case "drafts_changed":
			b.plansChanged()
		case "other":
			if strings.HasPrefix(e.Resource, "tpsUpdate") {
				b.changedElsewhere()
			}
		}
	}
}

// drain reads the conversations that changed, one at a time: a burst in one
// of them is a single read.
func (b *Bridge) drain(ctx context.Context) {
	l := b.live
	tries := map[string]int{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-l.kick:
		}
		time.Sleep(60 * time.Millisecond) // a burst comes together
		b.subscribe(ctx)
		for ctx.Err() == nil {
			l.mu.Lock()
			conv, held := "", false
			for c := range l.changed {
				if l.sending[c] > 0 || time.Since(l.sentAt[c]) < 300*time.Millisecond {
					held = true // the viewer's own message is still being stored
					continue
				}
				conv = c
				delete(l.changed, c)
				break
			}
			l.mu.Unlock()
			if conv == "" {
				if held {
					time.Sleep(100 * time.Millisecond)
					continue
				}
				break
			}
			if err := b.refresh(ctx, conv); err != nil && ctx.Err() == nil {
				log.Printf("teams: %v", err)
				if tries[conv]++; tries[conv] < 4 { // after that, poll finds it
					l.mu.Lock()
					l.changed[conv] = true
					l.mu.Unlock()
				} else {
					delete(tries, conv)
				}
				time.Sleep(time.Second)
			} else {
				delete(tries, conv)
			}
		}
	}
}

const maxEdits = 50 // of a conversation, between two reads of it

// refresh reads what is new in one conversation, and what changed in it.
func (b *Bridge) refresh(ctx context.Context, conv string) (failed error) {
	b.live.mu.Lock()
	edits := b.live.edits[conv]
	delete(b.live.edits, conv)
	b.live.mu.Unlock()
	pushed := conv
	defer func() {
		if failed != nil && len(edits) > 0 { // drain asks again
			b.live.mu.Lock()
			b.live.edits[pushed] = append(edits, b.live.edits[pushed]...)
			b.live.mu.Unlock()
		}
	}()
	conv, _, _ = strings.Cut(conv, ";")
	switch conv {
	case savedConv:
		b.syncSaved(ctx)
		return nil
	case callLogID:
		return b.readCallLog(ctx)
	}
	ch, ok := b.idOf(conv)
	if !ok {
		var err error
		if ch, ok, err = b.started(ctx, conv); !ok {
			return err
		}
	}
	if b.hiddenChannel(ch) {
		return nil
	}
	if err := b.bring(ctx, ch, conv, nil); err != nil {
		return err
	}
	edits, failed = b.changed(ctx, ch, conv, edits)
	return failed
}

// changed reads the messages with these ids that bring didn't: an edit, a
// reaction or a removal can be of any message, however old.
//
// left are those to ask for again; one Teams refuses doesn't hold the others.
func (b *Bridge) changed(ctx context.Context, ch, conv string, ids []string) (left []string, failed error) {
	st := b.state(ch)
	for _, id := range ids {
		ts, err := slackTS(id)
		if err != nil || !b.sess.World.Has(ch, ts) { // not shown: it comes as it is then
			continue
		}
		st.mu.Lock()
		just := slices.Contains(st.just, id)
		st.mu.Unlock()
		if just {
			continue
		}
		m, err := b.remote.one(ctx, conv, id)
		if isStatus(err, 404) {
			b.sess.World.Remove(ch, ts)
			continue
		}
		if err == nil {
			st.turn.Lock()
			if err = b.sync(ch, []rawMessage{m}); err == nil {
				b.archive.add(conv, []rawMessage{m}, false)
			}
			st.turn.Unlock()
		}
		var st statusError
		switch {
		case err == nil:
		case errors.Is(err, errNotThatOne), errors.As(err, &st) && st.status < 500 && st.status != 401 && st.status != 408 && st.status != 429:
			log.Printf("teams: %v", err) // an answer: asking again brings the same
		default:
			left, failed = append(left, id), err
		}
	}
	return left, failed
}

// hold keeps pushes for conv waiting while the viewer's message is stored.
func (b *Bridge) hold(conv string) (release func()) {
	l := b.live
	l.mu.Lock()
	l.sending[conv]++
	l.mu.Unlock()
	return func() {
		l.mu.Lock()
		if l.sending[conv]--; l.sending[conv] <= 0 {
			delete(l.sending, conv)
		}
		l.sentAt[conv] = time.Now()
		l.mu.Unlock()
	}
}

var subscribePath = regexp.MustCompile(`^/ups/[a-z0-9-]+/v1/pubsub/subscriptions/[0-9a-f-]{36}$`)

// subscribe asks for the presence of the people met since the last time.
func (b *Bridge) subscribe(ctx context.Context) {
	l := b.live
	l.mu.Lock()
	endpoint, trouter, first := l.endpoint, l.trouter, len(l.subbed) == 0
	l.mu.Unlock()
	if endpoint == "" {
		return
	}
	var ask []obj
	var who []string
	b.umu.RLock()
	l.mu.Lock()
	for _, u := range b.users {
		if len(ask) < 200 && strings.HasPrefix(u.MRI, "8:orgid:") && !l.subbed[u.MRI] {
			ask, who = append(ask, obj{"mri": u.MRI, "source": "ups"}), append(who, u.MRI)
		}
	}
	l.mu.Unlock()
	b.umu.RUnlock()
	if len(ask) == 0 {
		return
	}
	err := b.remote.ask(ctx, request{what: "presença", method: "POST", aud: audUPS, url: b.remote.ups + "/v1/pubsub/subscriptions/" + endpoint,
		body:    obj{"trouterUri": trouter, "shouldPurgePreviousSubscriptions": first, "subscriptionsToAdd": ask, "subscriptionsToRemove": []any{}},
		headers: obj{"x-ms-client-type": "cdlworker", "x-ms-client-version": "1415/1.0.0.2018090100", "x-ms-client-user-agent": "Teams-V2-Web", "x-ms-endpoint-id": endpoint, "x-ms-correlation-id": uuid()}}, nil)
	if err != nil {
		log.Printf("teams: %v", err)
	}
	l.mu.Lock()
	for _, m := range who { // even after a refusal: the polling still runs
		l.subbed[m] = true
	}
	l.mu.Unlock()
	if err == nil && len(ask) == 200 {
		l.poke()
	}
}

func mergePresence(availability, activity string) string {
	switch activity {
	case "InAMeeting", "InACall", "InAConferenceCall", "Presenting":
		return activity
	}
	return availability
}

func (b *Bridge) setPresence(mri, p string, quiet bool) {
	presence, text, emoji := presenceOf(p)
	if note, icon := b.noteOf(mri); note != "" || icon != "" {
		text, emoji = note, icon
	} else if mri == b.tenant.Self && p == "DoNotDisturb" {
		text, emoji = "", "" // the paused bell says it already
	}
	out, reply := b.awayOf(mri)
	b.sess.World.SetPresence(b.userID(mri), presence, demo.StatusLine{Text: text, Emoji: emoji, Until: b.noteUntil(mri),
		Away: out, Reply: reply, Paused: quiet && mri != b.tenant.Self})
	b.cameBack(mri, p)
}

// Touched is the viewer using the app.
func (b *Bridge) touch() {
	if b.remote == nil { // the made-up company
		return
	}
	l := b.live
	l.mu.Lock()
	l.touched = time.Now()
	wake := !l.active
	l.mu.Unlock()
	if wake {
		go b.presence(b.ctx)
	}
}

// present is whether colleagues should see the viewer as here.
func (b *Bridge) present() bool {
	b.live.mu.Lock()
	defer b.live.mu.Unlock()
	return b.remote.write && time.Since(b.live.touched) < idleAfter
}

// presence tells Teams when the viewer comes and goes.
func (b *Bridge) presence(ctx context.Context) {
	go b.tellDevice()
	on := b.present()
	l := b.live
	l.mu.Lock()
	same := l.active == on || !l.up
	l.active = on && l.up
	l.mu.Unlock()
	if same {
		return
	}
	state := "inactive"
	if on {
		state = "active"
	}
	var ok any
	if err := b.remote.page.eval(ctx, `(window.`+liveGlobal+` ? (window.`+liveGlobal+`.setActivity('`+state+`'), true) : false)`, &ok); err != nil && !errors.Is(err, context.Canceled) {
		log.Printf("teams: disponibilidade: %v", err)
	}
}

// typed is the viewer writing in ch.
func (b *Bridge) typed(ch, _ string) {
	b.touch()
	conv, ok := b.convOf(ch)
	if !ok || !b.remote.write || strings.HasPrefix(ch, "C") { // Teams shows it in chats
		return
	}
	go func() {
		ctx, cancel := b.writing()
		defer cancel()
		_ = b.remote.do(ctx, "digitando", "POST", audIC3, b.remote.conversation(conv, "")+"/messages",
			obj{"content": "", "messagetype": "Control/Typing", "contenttype": "Application/Message"}, nil)
	}()
}
