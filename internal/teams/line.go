package teams

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/huddle"
)

// Voice calls inside the app. The page only carries the signaling, with the
// viewer's session; the sound goes straight from this process to the other
// person, or to Teams' relays and mixer. What each request looks like comes
// from rusty-teams (crates/calling).

const (
	callService  = "https://api.flightproxy.teams.microsoft.com/api/v2/epconv"
	relayTokens  = "https://teams.microsoft.com/trap/tokens"
	relayHost    = "gateway-world.az.relay.teams.cloud.microsoft"
	echoBot      = "28:cf28171e-fcfd-47e4-a1d6-79460b0b3ca0"
	callClient   = "SkypeSpaces/1415/26091712213/os=mac; osVer=10.15; deviceType=computer; browser=chrome; browserVer=155.0.0.0/TsCallingVersion=2026.36.01.5/Ovb=97a9cc3f0dd74681da27f28dfcebcf05da30ef6e"
	callPlatform = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/155.0.0.0 Safari/537.36"
	noAnswer     = 60 * time.Second
	callAgent    = "callAgent/"
)

var (
	errNoAudio  = errors.New("teams: descrição de áudio inesperada")
	callHost    = regexp.MustCompile(`^api(-[a-z0-9-]+)?\.flightproxy\.teams\.microsoft\.com$`)
	backendHost = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)*\.skype\.com$`)
)

// allowedCall lets a call's requests through: only to Teams' calling proxy.
func allowedCall(method, raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return false
	}
	if method == "GET" {
		return raw == relayTokens
	}
	return callHost.MatchString(u.Host) && strings.HasPrefix(u.Path, "/api/v2/ep") && !strings.Contains(u.Path, "..")
}

// callRoute is a link from the service as the page can reach it: those to
// its backend go through the proxy.
func callRoute(raw string) string {
	u, err := url.Parse(raw)
	if err == nil && u.Scheme == "https" && u.User == nil && u.Port() == "" && backendHost.MatchString(u.Host) {
		return "https://api.flightproxy.teams.microsoft.com/api/v2/ep/" + strings.TrimPrefix(raw, "https://")
	}
	return raw
}

// lines are the calls going on, by id, and where Teams reports on them.
type lines struct {
	mu       sync.Mutex
	endpoint string
	base     string // the calls' socket's address
	down     bool   // that socket is gone, and what Teams sends there with it
	told     int    // how many times it said where it is
	on       map[string]*line
}

// connected takes the socket's address. When it is another one, the calls
// going on hear nothing more from Teams.
func (s *lines) connected(endpoint, base string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.down {
		log.Print("teams: canal de chamadas de volta")
	}
	moved := s.base != "" && s.base != base
	s.endpoint, s.base, s.down = endpoint, base, false
	s.told++
	if !moved {
		return
	}
	for _, l := range s.on {
		select {
		case l.events <- callEvent{scope: "own", name: "moved"}:
		default:
		}
	}
}

// at is the socket's address.
func (s *lines) at() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.base
}

func (s *lines) lost(why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.base != "" && !s.down {
		s.down = true
		log.Printf("teams: canal de chamadas caiu %s", why)
	}
}

func (s *lines) up() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.base != "" && !s.down
}

// socketBack is how long a call waits for the calls' socket; a var for tests.
var socketBack = 20 * time.Second

// wait returns once Teams can reach us. A call placed before that rings the
// other side and never learns that they answered.
func (s *lines) wait(ctx context.Context) error {
	most := time.After(socketBack)
	for !s.up() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-most:
			return errNoSocket()
		case <-time.After(50 * time.Millisecond):
		}
	}
	return nil
}

// reach has the calls' socket show that it is there before a call counts on it,
// and returns once Teams can reach us. What was last heard of it isn't enough:
// a page that loaded again takes the socket with it and says nothing.
func (b *Bridge) reach(ctx context.Context) error {
	if _, ok := b.remote.page.(pushes); ok {
		b.lines.mu.Lock()
		told := b.lines.told
		b.lines.mu.Unlock()
		asking, cancel := context.WithTimeout(ctx, reachIn)
		how, err := b.remote.ensureLive(asking, false, true)
		cancel()
		b.lines.mu.Lock()
		since := b.lines.told != told
		b.lines.mu.Unlock()
		if !since && (err != nil || how == "connecting" || how == "waiting") {
			b.lines.lost("ao conferir antes da chamada")
			b.live.retry()
		}
	}
	return b.lines.wait(ctx)
}

var (
	reachIn   = 8 * time.Second // for tests, both
	deafAfter = 7 * time.Second // Teams answers a call in two seconds, before anybody picks it up
	slowAfter = 2 * time.Second // a way through takes one second, or needs help
	againIn   = 4 * time.Second // how long the other side has to answer that
)

type callEvent struct {
	scope, name string
	body        json.RawMessage
	tag         string // of the address it came to: each offer has its own
}

// line is one call. It implements huddle.Line.
type line struct {
	b      *Bridge
	ch     string
	id     string // of the call, in our callback addresses
	in     *incoming
	echo   bool // a test call
	echoed bool // whose other side came (mu)
	video  bool // a test call with video lines too
	meet   *meetingAt
	into   string // where the huddle others are in already is (underway.go),
	goes   string // and which call that is

	from    obj
	leg     string // the media leg
	chain   string
	events  chan callEvent
	trace   func(string)
	tack    func(sdp string) bool // whether the other side is one of us
	soon    chan relayed          // relays asked for ahead of time
	askedAt string                // where the seats' cameras were asked for (mu)

	raising sync.Mutex   // one change of the viewer's hand at a time
	turning atomic.Int32 // changes of it still being told

	mu       sync.Mutex
	side     *huddle.Leg // the session's, once connected
	inviting sync.Mutex  // one invitation at a time
	grown    string      // the conversation made for a call between two that grew (mu)
	muted    silenced
	door     door
	telling  sync.Mutex // one telling of who waits at a time
	hand     struct {   // the viewer's, while it is up
		id    string
		seen  bool // the call told everybody of it
		waits bool // for the call to go through
		gone  string
		seq   int
	}
	links    map[string]string // the conversation's
	media    map[string]string // the media leg's
	seq      int
	up       bool
	room     time.Time
	people   map[string]huddle.LinePerson
	asked    map[string]rings // who was asked in later and isn't here yet, by MRI
	over     bool
	shows    bool // the viewer's screen went through, and may have been taken since
	replayed bool
	waiting  chan error      // who changed what the viewer sends, until it is answered
	minor    bool            // and it is only our addresses, said again
	sent     chan error      // the one whose offer was made last
	asking   string          // the tag of the last offer's callbacks
	past     map[string]bool // those of the ones it took the place of
	seats    []*seat
	refused  map[want]refusal
	pics     map[string]picture // by MRI
	told     struct {           // what the mixer knows the viewer sends
		once, camera, screen bool
		request              int
		over                 map[string]uint32 // screens that were on when the viewer's began
	}
	looks chan struct{}
	offer struct {
		sdp   string
		mixer bool
	}
	// the connection there is; only Run's goroutine touches these
	direct bool      // straight to the other person: with video lines
	shape  callShape // its lines
	theirs string    // the other side's last description

	picked chan struct{} // closed once the viewer answers or declines
}

// Line is the call for conversation ch: the one ringing there, or a new one.
func (b *Bridge) Line(ch string) huddle.Line {
	b.ringing.mu.Lock()
	rings := b.ringing.line
	if b.ringing.ch != ch {
		rings = nil
	}
	b.ringing.mu.Unlock()
	if rings != nil {
		return rings
	}
	l := b.newLine(ch)
	if m, ok := b.meeting(ch); ok {
		l.meet = &m
	}
	if u, on := b.entered(ch); on && u.at != "" {
		l.enter(u)
	}
	if b.yours(ch) {
		l.echo, l.video = true, true
	}
	return l
}

// yours reports the viewer's chat with themselves. A huddle there is a test
// call: Teams' echo service says back what it heard.
func (b *Bridge) yours(ch string) bool {
	conv, _ := b.convOf(ch)
	return conv == notesID
}

func (b *Bridge) newLine(ch string) *line {
	return &line{b: b, ch: ch, id: uuid(), leg: strings.ToUpper(uuid()), chain: uuid(), events: make(chan callEvent, 64), links: map[string]string{}, media: map[string]string{}, seq: 2, people: map[string]huddle.LinePerson{}, pics: map[string]picture{}, looks: make(chan struct{}, 1), picked: make(chan struct{}), tack: byTack}
}

func (l *line) logf(f string, a ...any) {
	s := fmt.Sprintf(f, a...)
	if l.trace != nil {
		l.trace(s)
	}
	log.Print("teams: chamada: " + s)
}

// callback is an address of ours for Teams to report event at.
func (l *line) callback(scope, event string) string {
	return l.tagged(newToken()[:8], scope, event)
}

func (l *line) tagged(tag, scope, event string) string {
	l.b.lines.mu.Lock()
	base := l.b.lines.base
	l.b.lines.mu.Unlock()
	return base + callAgent + l.id + "/" + tag + "/" + scope + "/" + event + "/"
}

// offers are the addresses for what becomes of an offer. An answer to one
// before it, that was taken back meanwhile, isn't this one's.
func (l *line) offers() obj {
	tag := newToken()[:8]
	l.mu.Lock()
	if l.past == nil {
		l.past = map[string]bool{}
	}
	if l.asking != "" {
		l.past[l.asking] = true
	}
	l.asking = tag
	l.mu.Unlock()
	return obj{"mediaAnswer": l.tagged(tag, "call", "mediaAnswer"), "rejection": l.tagged(tag, "call", "rejection")}
}

func (l *line) stale(e callEvent) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.past[e.tag]
}

func (l *line) callbacks(scope string, names ...string) obj {
	o := obj{}
	for _, n := range names {
		o[n] = l.callback(scope, n)
	}
	return o
}

func (l *line) acceptanceLinks() obj {
	return l.callbacks("call", "mediaRenegotiation", "transfer", "replacement", "balanceUpdate", "retargetCompletion", "controlVideoStreaming", "updateMediaDescriptions")
}

func (l *line) mediaControl() obj { return l.callbacks("call", "controlVideoStreaming", "csrcInfo") }

func (l *line) content(sdp string) obj {
	return obj{"contentType": "application/sdp-ngc-1.0", "blob": sdp, "clientLocation": "BR", "mediaLegId": l.leg}
}

func (l *line) conversationRequest() obj {
	return obj{
		"conversationType": nil, "subject": nil, "suppressDialout": l.echo || l.meet != nil || l.into != "",
		"roster":     obj{"type": "Delta", "rosterUpdate": l.callback("conversation", "rosterUpdate")},
		"properties": obj{"allowConversationWithoutHost": true, "enableGroupCallEventMessages": true, "enableGroupCallUpgradeMessage": false, "enableGroupCallMeetupGeneration": false},
		"links": l.callbacks("conversation", "conversationEnd", "conversationUpdate", "localParticipantUpdate", "addParticipantSuccess", "addParticipantFailure",
			"addModalitySuccess", "addModalityFailure", "confirmUnmute", "receiveMessage", "contentSharingUpdate", "contentSharingEnd"),
	}
}

func endpointState(seq int, muted bool) obj {
	return obj{"endpointStateSequenceNumber": seq, "state": obj{"isMuted": muted},
		"endpointProperties": obj{"additionalEndpointProperties": obj{"infoShownInReportMode": "FullInformation"}}}
}

// post makes one of the call's requests.
func (l *line) post(ctx context.Context, what, method, target string, body, out any) error {
	if target == "" {
		return fmt.Errorf("teams: %s sem endereço", what)
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	t0 := time.Now()
	err := l.b.remote.ask(ctx, request{what: what, method: method, aud: audIC3, url: callRoute(target), body: body, headers: obj{
		"X-Microsoft-Skype-Chain-ID": l.chain, "X-Microsoft-Skype-Message-ID": uuid(), "X-Microsoft-Skype-Client": callClient, "X-MS-Migration": "True"}}, out)
	if err != nil {
		l.logf("%s: %v", what, err)
	} else {
		l.logf("%s em %d ms", what, time.Since(t0).Milliseconds())
	}
	return err
}

type relayed struct {
	servers []huddle.ICEServer
	err     error
}

// relaysSoon asks for relays now, for relays to have them when they are needed:
// while it rings, or while Teams' socket is looked into.
func (l *line) relaysSoon(ctx context.Context) {
	soon := make(chan relayed, 1)
	l.soon = soon
	go func() {
		servers, err := l.b.relays(ctx)
		soon <- relayed{servers, err}
	}()
}

func (l *line) relays(ctx context.Context) ([]huddle.ICEServer, error) {
	select {
	case r := <-l.soon:
		if r.err == nil {
			return r.servers, nil
		}
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return l.b.relays(ctx) // the page may not have been there yet
}

func (b *Bridge) relays(ctx context.Context) ([]huddle.ICEServer, error) {
	var t struct {
		Tokens []struct{ Username, Password string } `json:"relay"`
	}
	err := b.remote.ask(ctx, request{what: "relay de áudio", method: "GET", aud: audIC3, url: relayTokens, keepTokens: true,
		headers: obj{"api-version": "2", "X-MS-Migration": "True"}}, &t)
	if err != nil {
		return nil, err
	}
	if len(t.Tokens) == 0 {
		return nil, errors.New("teams: sem relay de áudio")
	}
	return []huddle.ICEServer{{URLs: []string{"turn:" + relayHost + ":3478?transport=udp", "turn:" + relayHost + ":443?transport=tcp", "turns:" + relayHost + ":443?transport=tcp"},
		Username: t.Tokens[0].Username, Credential: t.Tokens[0].Password}}, nil
}

// Run implements huddle.Line.
func (l *line) Run(ctx context.Context, leg *huddle.Leg) (err error) {
	b := l.b
	reach := b.reach
	if l.in != nil { // it just came through there
		reach = b.lines.wait
	}
	if l.soon == nil {
		l.relaysSoon(ctx)
	}
	if err := reach(ctx); err != nil {
		return err
	}
	if err := l.open(); err != nil {
		return err
	}
	l.room = time.Now()
	accepted, cut := false, false // cut: we end it, and Teams may think it goes on
	defer func() {
		l.show("sh_room_leave", true)
		if !strings.HasPrefix(l.ch, "D") {
			there, been := l.around()
			defer b.left(l.ch, there, been)
		}
		defer l.close()
		if err != nil || cut || ctx.Err() != nil {
			bye, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			l.hangup(bye, accepted)
		}
	}()
	servers, err := l.relays(ctx)
	if err != nil { // most calls find a way without one
		l.logf("sem relay: %v", err)
	}
	if l.in != nil {
		close(l.picked)
		b.unring(l.in.ID)
		if err := l.accept(ctx, leg, servers); err != nil {
			return err
		}
		accepted = true
	} else if err := l.dial(ctx, leg, servers); err != nil {
		return err
	}
	if l.in != nil && !l.direct { // the mixer's own lines are folded: ours take their place
		if err := l.reoffer(ctx, leg, servers); err != nil {
			l.logf("vídeo do grupo: %v", err)
		}
	}
	watching, stop := context.WithCancel(ctx)
	defer stop()
	go l.watchSeats(watching, leg)
	l.show("sh_room_join", false)
	giveUp := time.NewTimer(noAnswer)
	defer giveUp.Stop()
	alive := time.NewTicker(10 * time.Minute)
	defer alive.Stop()
	heard := time.NewTicker(time.Second)
	defer heard.Stop()
	again, once, lost := 0, false, false // once: there was sound; lost: and it went
	find := &search{}
	var coming, shut, moved, asked, restarted time.Time // another connection; closed by them; our address; Teams of it; our own search
	untold, telling, tries := false, false, 0           // Teams doesn't know our address; is being told; didn't take it so often
	looking := false                                    // for another way, once Teams was told
	doubt, unknown := false, int64(-1)                  // the call may have another address than the one we know; packets heard when Teams didn't know it
	var held json.RawMessage                            // theirs, while ours is on its way
	var agreed, gaveWay, unknownAt time.Time            // on another way they asked for; in place of ours; when it didn't know it
	var answered time.Time                              // an offer of theirs: the call is there
	type notice struct {
		at, leg string
		err     error
	}
	told := make(chan notice, 1)
	tell := func() {
		telling, asked = true, time.Now()
		at, leg := l.b.lines.at(), l.link("callLeg")
		go func() {
			short, cancel := context.WithTimeout(ctx, 6*time.Second)
			defer cancel()
			told <- notice{at, leg, l.register(short)}
		}()
	}
	// theirs answers an offer of theirs, in place of any of ours.
	theirs := func(body json.RawMessage) {
		held = nil
		if done := l.answered(); done != nil {
			leg.Withdraw()
			done <- errVideoCrossed()
		}
		direct, at := l.direct, l.link("callLeg")
		if err := l.renegotiate(ctx, leg, servers, body); err != nil {
			l.logf("renegociação: %v", err)
		} else if answered, looking = time.Now(), false; lost {
			agreed = answered
			find.agreed(agreed)
		}
		if l.link("callLeg") != at {
			doubt, unknown = false, -1
		} else {
			doubt = doubt || direct != l.direct || !l.direct
		}
	}
	slow := time.NewTicker(slowAfter / 4)
	defer slow.Stop()
	var said time.Time // when they last had our addresses
	if accepted {
		said = time.Now()
	}
	early := map[string]bool{} // who answered before anybody picked up
	deaf := time.NewTimer(deafAfter)
	defer deaf.Stop()
	for {
		select {
		case <-deaf.C:
			if !accepted { // a socket that is dead comes back at another address: own/moved
				l.logf("nenhuma resposta do Teams desde que chamou: confiro o canal")
				b.Woke()
			}
		case <-slow.C:
			// Teams offers again after a quarter of a minute without a way
			// through, and that offer opens it: so does ours, sooner
			wait := slowAfter
			switch {
			case again > 0:
				wait = againIn + slowAfter
			case l.in != nil: // they called, and are about to say theirs again themselves
				wait = 2 * slowAfter
			case leg.Open(): // only the keys are missing
				wait = slowAfter * 3 / 4
			}
			if st := leg.State(); accepted && l.direct && !once && (st == "new" || st == "connecting") && again < 2 && time.Since(said) >= wait {
				again, said = again+1, time.Now()
				l.logf("ainda sem som com a outra pessoa (%s; %s): digo os endereços de novo", st, leg.Tries())
				go func() {
					if err := l.sayAgain(); err != nil {
						l.logf("endereços de novo: %v", err)
					}
				}()
			}
		case <-ctx.Done():
			return nil
		case <-giveUp.C:
			if !accepted {
				return huddle.ErrNoAnswer
			}
		case <-heard.C:
			now, st := time.Now(), leg.State()
			retell := untold && !telling && now.Sub(asked) > 3*time.Second<<tries
			if st == "connected" {
				if retell {
					tell()
				}
				if lost {
					l.logf("o som voltou depois de %v", now.Sub(find.since).Round(time.Second))
					leg.Lost(false)
				}
				once, lost, looking, coming, shut, held, agreed = true, false, false, time.Time{}, time.Time{}, nil, time.Time{}
				// they are heard all the same, or muted and still there: a connection
				// whose other side is gone doesn't look fine for longer than five seconds
				if in, _ := leg.Inbound(); unknown >= 0 && (in > unknown+10 || now.Sub(unknownAt) > 7*time.Second) {
					doubt, unknown = true, -1
				}
				find.found()
				continue
			}
			if !accepted || !once && st != "failed" { // on its way
				continue
			}
			if once && !lost && (st == "new" || st == "connecting") { // another connection, as the group's
				if coming.IsZero() {
					coming = now
				}
				if now.Sub(coming) < 8*time.Second {
					continue
				}
			}
			if held != nil && (!leg.Asked() || now.Sub(restarted) >= oursFor) { // ours was refused, or never came there
				l.logf("a nossa procura ficou sem resposta: vale a da outra pessoa")
				theirs(held)
				gaveWay = time.Now()
				continue
			}
			if st != "closed" {
				shut = time.Time{}
			} else if shut.IsZero() {
				shut = now
			}
			find.theirs = l.in != nil && l.direct // the mixer never looks itself
			look, over := find.lost(st, now.Sub(moved) < 20*time.Second, now)
			switch since := now.Sub(find.since); {
			case over || !once && since >= 5*time.Second: // a mute huddle that looks fine helps nobody
				l.logf("encerrada (o som não conectou, %s)", st)
				cut = true
				return errNoSound()
			case st == "closed" && l.direct: // they closed it: that is a hang-up, and its word didn't come
				if now.Sub(shut) >= closedFor {
					l.logf("encerrada (a outra pessoa fechou a conexão)")
					cut = true
					return nil
				}
				continue
			case !once:
				continue
			}
			if !lost {
				l.logf("o som caiu (%s)", st)
				lost = true
				leg.Lost(true)
			}
			// Teams first: without it nobody hears of another way, and this one
			// is given up for it
			if looking = looking || look && held == nil; looking && !telling {
				tell()
			} else if retell {
				tell()
			}
		case r := <-told:
			if gone(r.err) && lost && len(l.events) > 0 { // Teams may be saying where the call is now
				told <- r
				continue
			}
			telling = false
			// our address changed meanwhile, or the call's, or they said something
			// since: it says nothing of how things are now
			if r.at != l.b.lines.at() || r.leg != l.link("callLeg") || gone(r.err) && asked.Before(answered) {
				untold, tries = true, 0
				tell()
				continue
			}
			if r.err == nil {
				doubt, unknown, tries = false, -1, 0
			} else {
				l.logf("o Teams não soube onde estamos: %v", r.err)
				tries++
				if gone(r.err) && !lost && unknown < 0 {
					unknown, _ = leg.Inbound()
					unknownAt = time.Now()
				}
			}
			untold = r.err != nil && tries < mostTries
			if !lost || leg.State() == "connected" {
				continue
			}
			if gone(r.err) && !doubt { // they hung up, and that didn't reach us either
				l.logf("encerrada (a chamada não existe mais)")
				cut = true
				return nil
			}
			if !looking {
				continue
			}
			looking = false
			if !reached(r.err) {
				find.failed(time.Now())
				continue
			}
			l.logf("procuro outro caminho")
			if l.direct {
				go func() {
					if err := l.change("restart", lookAgain); err != nil {
						l.logf("outro caminho: %v", err)
					}
				}()
				continue
			}
			short, cancel := context.WithTimeout(ctx, 8*time.Second)
			err := l.reoffer(short, leg, servers)
			if cancel(); err != nil {
				l.logf("outro caminho até o grupo: %v", err)
				if doubt && gone(err) { // neither address: it is the call that is over
					cut = true
					return nil
				}
				find.failed(time.Now())
			}
		case <-alive.C:
			if tries = 0; accepted && !telling {
				tell()
			}
		case e := <-l.events:
			if e.scope != "own" {
				deaf.Stop()
			}
			switch e.scope + "/" + e.name {
			case "call/acceptance":
				var a struct {
					A struct {
						Links map[string]any `json:"links"`
						Media struct {
							Blob  string `json:"blob"`
							Mixer bool   `json:"fromMixer"`
						} `json:"mediaContent"`
						By         struct{ ID, DisplayName string } `json:"acceptedBy"`
						Controller string                           `json:"controllerName"`
					} `json:"callAcceptance"`
				}
				if err := json.Unmarshal(e.body, &a); err != nil {
					return err
				}
				if accepted {
					if a.A.Media.Mixer { // someone was added: the mixer takes the call over
						l.keep(a.A.Links)
						if err := l.reoffer(ctx, leg, servers); err != nil {
							l.logf("passagem para o grupo: %v", err)
						}
					}
					continue
				}
				sdp, err := plainSDP(a.A.Media.Blob, l.shape, true)
				if err != nil {
					return err
				}
				if err := leg.Answer(sdp); err != nil {
					return err
				}
				l.theirs = a.A.Media.Blob
				l.logf("endereços da outra pessoa: %s; %s", addresses(l.theirs), answeredBy(l.theirs, early))
				l.keep(a.A.Links)
				if a.A.Media.Mixer && l.direct { // it took a call to one person
					l.direct = false
					leg.StopVideo()
					if err := l.reoffer(ctx, leg, servers); err != nil {
						l.logf("vídeo do grupo: %v", err)
					}
				} else {
					l.inGroup(ctx, leg)
				}
				accepted = true
				l.logf("atendida (grupo: %v)", a.A.Media.Mixer)
				if a.A.Controller == "lobby" {
					l.logf("na sala de espera")
					l.b.notice(tr("Você está na sala de espera. Alguém da reunião precisa deixar você entrar."))
				}
				l.connected(leg, a.A.By.ID)
				said = time.Now()
				if l.echo {
					if err := l.addEcho(ctx); err != nil {
						return err
					}
				}
			case "call/progress":
				giveUp.Reset(noAnswer)
			case "call/mediaAnswer":
				var a struct {
					A struct {
						Links map[string]any `json:"links"`
						Media struct {
							Blob string `json:"blob"`
						} `json:"mediaContent"`
					} `json:"mediaAnswer"`
				}
				if json.Unmarshal(e.body, &a) != nil {
					continue
				}
				if !accepted {
					early[whose(a.A.Media.Blob)] = true
				} else if l.stale(e) {
					l.logf("resposta a uma oferta que já não vale")
				} else if l.reoffered() {
					if sdp, err := plainSDP(a.A.Media.Blob, l.shape, true); err == nil {
						if err := leg.Answer(sdp); err != nil {
							l.logf("%v", err)
						}
						l.theirs = a.A.Media.Blob
						l.keep(a.A.Links)
						l.inGroup(ctx, leg)
					}
				} else if done := l.settled(); done != nil || leg.Asked() { // one that took long still opens a way
					sdp, err := plainSDP(a.A.Media.Blob, l.shape, true)
					if err == nil {
						err = leg.Reanswered(sdp)
					}
					if err == nil {
						l.theirs, held, restarted = a.A.Media.Blob, nil, time.Time{}
						l.logf("endereços da outra pessoa: %s", addresses(l.theirs))
					} else {
						l.logf("resposta: %v", err)
						leg.Withdraw()
					}
					if done != nil {
						done <- err
					}
				} else if lost && time.Since(gaveWay) < lookAgain { // they took ours, and we theirs just before: nothing fits
					agreed = time.Time{}
					find.again(time.Now())
				}
				if u := linkOf(a.A.Links["mediaAcknowledgement"]); u != "" {
					_ = l.post(ctx, "confirmação de áudio", "POST", u, nil, nil)
				}
			case "own/moved":
				l.logf("o canal mudou de endereço no meio da ligação (atendida: %v)", accepted)
				if !accepted {
					return errNoSocket()
				}
				moved, untold, tries, agreed = time.Now(), true, 0, time.Time{}
				if !telling { // else once that is through
					tell()
				}
			case "own/tested":
				l.logf("encerrada (o teste acabou)")
				cut = true
				return nil
			case "own/video", "own/restart":
				l.begun()
				var err error
				if restart := e.name == "restart"; !restart || lost && leg.State() != "connected" && time.Since(agreed) >= lookAgain {
					err = l.changeVideo(ctx, leg, restart)
					if restart && err == nil {
						restarted = time.Now()
					}
				} else if done := l.settled(); done != nil { // the sound came back meanwhile, or is about to
					done <- nil
				}
				if err != nil {
					leg.Withdraw()
				}
				if err != nil || !l.direct { // the mixer's answer is all there is
					if done := l.settled(); done != nil {
						done <- err
					}
				}
				if doubt && lost && e.name == "restart" && gone(err) { // neither address: it is the call that is over
					l.logf("encerrada (a chamada não existe mais)")
					cut = true
					return nil
				}
			case "call/mediaAcknowledgement": // to an answer of ours: a new connection may have other addresses
				at := l.link("callLeg")
				l.keep(linksIn(e.body))
				if l.link("callLeg") != at {
					doubt, unknown = false, -1
				}
			case "call/rejection":
				if l.stale(e) {
					continue
				}
				leg.Withdraw()
				var no struct {
					Is struct {
						Code int `json:"code"`
						Sub  int `json:"subCode"`
					} `json:"mediaNegotiationFailure"`
				}
				_ = json.Unmarshal(e.body, &no)
				l.logf("oferta recusada (%d/%d)", no.Is.Code, no.Is.Sub)
				if done := l.settled(); done != nil {
					if no.Is.Code == crossedCode { // both cameras at once, say: theirs is on its way, and ours goes again
						done <- errVideoCrossed()
					} else {
						done <- errVideoRefused()
					}
				}
			case "call/mediaRenegotiation", "call/newMediaOffer":
				if l.in == nil && l.direct && lost && leg.Asked() && time.Since(restarted) < oursFor && l.tack(l.theirs) {
					// two Tacks look for another way, and each would answer what the
					// other took back: the caller's goes first
					l.logf("a outra pessoa também procura outro caminho: o nosso vai primeiro")
					held = e.body
					continue
				}
				theirs(e.body) // both at once: theirs goes first
			case "call/controlVideoStreaming": // how Teams' own asks for a picture that needs no other
				if bytes.Contains(e.body, []byte("KeyFrame=1")) || bytes.Contains(e.body, []byte(`"KeyFrame":1`)) {
					l.logf("pedem uma imagem inteira")
					leg.Refresh()
				}
			case "conversation/rosterUpdate", "conversation/conversationUpdate":
				l.roster(leg, e.body)
			case "conversation/addParticipantFailure":
				l.unanswered(e.body)
			case "conversation/admitParticipantFailure", "conversation/removeParticipantFailure":
				l.doorShut(e.body)
			case "conversation/receiveMessage":
				l.message(leg, e.body)
			case "conversation/conversationEnd", "call/end":
				var end struct {
					Call struct {
						Code   int    `json:"code"`
						Sub    int    `json:"subCode"`
						Phrase string `json:"phrase"`
					} `json:"callEnd"`
				}
				_ = json.Unmarshal(e.body, &end)
				l.logf("encerrada (%d/%d %s)", end.Call.Code, end.Call.Sub, end.Call.Phrase)
				if !accepted {
					return huddle.ErrNoAnswer
				}
				return nil
			}
		}
	}
}

func linkOf(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case map[string]any:
		s, _ := v["href"].(string)
		return s
	}
	return ""
}

func (l *line) keep(links map[string]any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for k, v := range links {
		if u := linkOf(v); u != "" {
			if k == "applyChannelParameters" && l.media[k] != u {
				l.look()
			}
			l.media[k] = u
		}
	}
}

// linksIn are the call's addresses in an event: beside what it is about, and
// inside. Others may be somebody else's.
func linksIn(raw json.RawMessage) map[string]any {
	all := map[string]any{}
	take := func(raw json.RawMessage) {
		var links map[string]any
		_ = json.Unmarshal(raw, &links)
		for _, name := range []string{"callLeg", "mediaRenegotiation", "applyChannelParameters", "updateMediaDescriptions"} {
			if links[name] != nil {
				all[name] = links[name]
			}
		}
	}
	var by map[string]json.RawMessage
	if json.Unmarshal(raw, &by) != nil {
		return all
	}
	take(by["links"])
	for name, v := range by {
		var in struct {
			Links json.RawMessage `json:"links"`
		}
		if name != "links" && json.Unmarshal(v, &in) == nil {
			take(in.Links)
		}
	}
	return all
}

func (l *line) link(name string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if u := l.media[name]; u != "" {
		return u
	}
	return l.links[name]
}

func (l *line) reoffered() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	r := l.replayed
	l.replayed = false
	return r
}

type conversationAnswer struct {
	Controller string         `json:"conversationController"`
	Links      map[string]any `json:"links"`
	Meeting    *meetingRules  `json:"meetingDetails"`
}

func (l *line) joined(a conversationAnswer) {
	l.rules(a.Meeting)
	l.mu.Lock()
	news := false
	for k, v := range a.Links {
		if u := linkOf(v); u != "" {
			news = news || l.links[k] == ""
			l.links[k] = u
		}
	}
	takes := strings.Join(slices.Sorted(maps.Keys(l.links)), ", ")
	l.mu.Unlock()
	if news {
		l.logf("a conversa aceita: %s", takes)
	}
}

// others are the people of the conversation, as Teams writes them.
func (l *line) others() (to []obj, conv string) {
	b := l.b
	b.umu.RLock()
	defer b.umu.RUnlock()
	for _, id := range b.members[l.ch] {
		if u := b.users[id]; u.MRI != "" && u.MRI != b.tenant.Self {
			to = append(to, obj{"id": u.MRI, "displayName": u.Name})
		}
	}
	return to, b.convs[l.ch]
}

func (l *line) dial(ctx context.Context, leg *huddle.Leg, servers []huddle.ICEServer) error {
	to, conv := l.others()
	if l.meet != nil {
		at, err := l.b.locate(ctx, *l.meet)
		if err != nil {
			return err
		}
		l.meet = &at
	}
	if l.echo || l.meet != nil || l.into != "" { // nobody is rung
		to = []obj{}
	} else if len(to) == 0 {
		return errors.New("teams: ninguém para chamar aqui")
	}
	direct := len(to) == 1 && strings.HasPrefix(l.ch, "D")
	seats := mixerSeats
	if l.echo && !l.video {
		seats = 0
	}
	offer, err := leg.Offer(ctx, servers, direct, seats)
	if err != nil {
		return err
	}
	l.direct, l.shape = direct, offered(leg.Mids())
	sdp, err := teamsSDP(offer, direct, l.shape, "", false)
	if err != nil {
		return err
	}
	l.logf("nossos endereços: %s", addresses(sdp))
	media, group, info, data := l.content(sdp), any(nil), any(nil), any(nil)
	switch {
	case direct:
		media["requiredFeatures"] = "nonByPass"
	default:
		media["mediaDescriptions"] = obj{"descriptions": []any{}, "requestId": 1}
		if l.meet != nil {
			group = obj{"threadId": l.meet.thread, "messageId": l.meet.message}
			info = obj{"tenantId": l.meet.tenant, "organizerId": l.meet.organizer}
			data = l.meet.code.data()
		} else if !l.echo {
			group = obj{"threadId": conv, "messageId": nil}
		}
	}
	req := l.conversationRequest()
	if l.echo {
		req["scenario"] = "UserInitiatedTestCall"
	}
	what, at, people := "ligar", callService, obj{"from": l.from, "to": to}
	if l.into != "" {
		what, at, people = "entrar", l.into, obj{"from": l.from}
	}
	var a conversationAnswer
	err = l.post(ctx, what, "POST", at, obj{
		"conversationRequest": req, "contentSharing": nil, "participants": people,
		"capabilities": nil, "endpointCapabilities": 73463, "clientEndpointCapabilities": 47150826, "endpointMetadata": obj{"holographicCapabilities": 3},
		"groupContext": nil, "groupChat": group, "meetingInfo": info, "meetingData": data, "endpointState": endpointState(2, leg.Muted()),
		"callInvitation": obj{"callModalities": []string{"Audio"}, "replaces": nil, "transferor": nil, "clientTransferContext": nil, "customContext": nil,
			"links":                           l.callbacks("call", "progress", "mediaAnswer", "acceptance", "redirection", "end"),
			"clientContentForMediaController": l.mediaControl(), "pstnContent": obj{"emergencyCallCountry": "", "platformName": callPlatform, "publicApiCall": false},
			"emergencyContent": nil, "mediaContent": media},
	}, &a)
	if l.into != "" && (isStatus(err, 404) || isStatus(err, 410)) {
		l.b.huddleOver(l.ch, l.goes)
		return errHuddleOver()
	}
	if err != nil {
		return err
	}
	if len(to) > 0 {
		leg.Ringing()
	}
	l.joined(a)
	return nil
}

// open makes the call known to the calls' socket.
func (l *line) open() error {
	b := l.b
	b.lines.mu.Lock()
	defer b.lines.mu.Unlock()
	if b.lines.base == "" {
		return errors.New("teams: o canal de chamadas ainda não conectou")
	}
	if b.lines.on[l.id] == nil {
		b.lines.on[l.id] = l
		l.from = obj{"id": b.tenant.Self, "displayName": b.nameOf(demo.SelfID), "endpointId": b.lines.endpoint, "participantId": uuid(), "languageId": "pt-br"}
	}
	return nil
}

func (l *line) close() {
	l.b.lines.mu.Lock()
	delete(l.b.lines.on, l.id)
	l.b.lines.mu.Unlock()
	l.mu.Lock()
	was := l.up
	l.mu.Unlock()
	if was {
		go l.b.tellDevice()
	}
}

// attach takes hold of a ringing call: Teams tells us when the caller gives
// up, and the caller hears it ring.
func (l *line) attach(ctx context.Context) error {
	if err := l.open(); err != nil {
		return err
	}
	body := obj{"attach": obj{"requireMediaContent": true, "links": obj{"end": l.callback("call", "end")}}, "capabilities": nil, "endpointCapabilities": 73463}
	if l.in.Controller != "" {
		req := l.conversationRequest()
		body["additionalActions"] = []obj{{"name": "join", "url": l.in.Controller, "waitForResponse": true, "input": obj{
			"conversationRequest": obj{"roster": req["roster"], "links": req["links"]}, "participants": obj{"from": l.from},
			"endpointMetadata": obj{"holographicCapabilities": 3}, "endpointCapabilities": 73463}}}
	}
	var a struct {
		Invitation struct {
			Links map[string]any `json:"links"`
			Media struct {
				Blob  string `json:"blob"`
				Mixer bool   `json:"fromMixer"`
			} `json:"mediaContent"`
		} `json:"callInvitation"`
		Actions []struct {
			Output conversationAnswer `json:"output"`
		} `json:"additionalActionResponses"`
	}
	if err := l.post(ctx, "atender", "POST", l.in.Attach, body, &a); err != nil {
		return err
	}
	l.keep(a.Invitation.Links)
	if len(a.Actions) > 0 {
		l.joined(a.Actions[0].Output)
	}
	l.offer.sdp, l.offer.mixer = a.Invitation.Media.Blob, a.Invitation.Media.Mixer
	if u := l.link("progress"); u != "" {
		_ = l.post(ctx, "tocando", "POST", u, obj{"callProgress": obj{"sender": l.from, "status": "ringing", "phrase": "ringing"}}, nil)
	}
	return nil
}

// ring waits, while the call rings here, for the caller to give up or for
// another of the viewer's devices to take it.
func (l *line) ring(ctx context.Context) {
	for {
		select {
		case <-l.picked:
			return
		case <-ctx.Done():
			l.close()
			return
		case <-time.After(ringFor):
			l.close()
			return
		case e := <-l.events:
			if e.name == "end" || e.name == "conversationEnd" {
				go l.b.rangOut(l.b.unring(l.in.ID), *l.in, l.in.at)
				l.close()
				return
			}
		}
	}
}

// decline refuses the call on all the viewer's devices.
func (l *line) decline(ctx context.Context) {
	close(l.picked)
	defer l.close()
	_ = l.post(ctx, "recusar", "DELETE", l.link("callLeg"), obj{"callEnd": obj{"code": 603, "subCode": 0, "phrase": "CallEndReasonLocalUserInitiated", "resultCategories": []string{"Success"}}}, nil)
}

func (l *line) accept(ctx context.Context, leg *huddle.Leg, servers []huddle.ICEServer) error {
	l.direct, l.theirs = !l.offer.mixer, l.offer.sdp
	l.shape = shapeOf(l.theirs, l.direct)
	offer, err := plainSDP(l.theirs, l.shape, false)
	if err != nil {
		return err
	}
	local, err := leg.Accept(ctx, servers, offer, l.shape.mids(), l.direct)
	if err != nil {
		return err
	}
	sdp, err := teamsSDP(local, l.direct, l.shape, l.theirs, true)
	if err != nil {
		return err
	}
	var ok struct {
		A struct {
			Links map[string]any `json:"links"`
		} `json:"callAcceptanceAcknowledgement"`
	}
	if err := l.post(ctx, "aceitar", "POST", l.link("acceptance"), obj{"callAcceptance": obj{
		"acceptedBy": l.from, "acceptedCallModalities": kinds(false, false, l.theirs), "endpointCapabilities": 73463, "clientEndpointCapabilities": 47150826,
		"links": l.acceptanceLinks(), "clientContentForMediaController": l.mediaControl(), "mediaContent": l.content(sdp),
		"pstnContent": obj{"emergencyCallCountry": "", "platformName": callPlatform, "publicApiCall": false}, "callKeepAliveInterval": nil}}, &ok); err != nil {
		return err
	}
	l.keep(ok.A.Links)
	l.connected(leg, l.in.Caller)
	return nil
}

// crossedCode is Teams' for an offer that met one of the other side's.
const crossedCode = 491

func (l *line) renegotiate(ctx context.Context, leg *huddle.Leg, servers []huddle.ICEServer, raw json.RawMessage) error {
	var by map[string]json.RawMessage
	if err := json.Unmarshal(raw, &by); err != nil {
		return err
	}
	for _, v := range by {
		var o struct {
			Links map[string]any `json:"links"`
			Media struct {
				Blob  string `json:"blob"`
				Mixer bool   `json:"fromMixer"`
			} `json:"mediaContent"`
		}
		if json.Unmarshal(v, &o) != nil || o.Media.Blob == "" {
			continue
		}
		direct := !o.Media.Mixer
		shape, goesOn := shapeOf(o.Media.Blob, direct), !direct && l.shape.goesOn(o.Media.Blob)
		if goesOn {
			shape = l.shape
		}
		refuse := func(err error) error { // else they wait for an answer, and change nothing meanwhile
			if u := linkOf(o.Links["rejection"]); u != "" && ctx.Err() == nil {
				_ = l.post(ctx, "recusa da oferta", "POST", u, obj{"mediaNegotiationFailure": obj{
					"sender": l.from, "code": 488, "subCode": 3102, "phrase": "CallEndReasonMediaAnswerError"}}, nil)
			}
			return err
		}
		offer, err := plainSDP(o.Media.Blob, shape, false, l.shape...)
		if err != nil {
			return refuse(err)
		}
		if shape.screenOn(o.Media.Blob) {
			l.screenTaken(leg)
		}
		if !direct && !goesOn {
			leg.StopVideo()
		}
		local, err := leg.Accept(ctx, servers, offer, shape.mids(), direct)
		if err != nil {
			return refuse(err)
		}
		sdp, err := teamsSDP(local, direct, shape, o.Media.Blob, true)
		if err != nil {
			return refuse(err)
		}
		l.direct, l.shape, l.theirs = direct, shape, o.Media.Blob
		l.logf("endereços da outra pessoa: %s; os nossos: %s", addresses(l.theirs), addresses(sdp))
		camera, screen := leg.Sends()
		err = l.post(ctx, "resposta de áudio", "POST", linkOf(o.Links["mediaAnswer"]), obj{"mediaAnswer": obj{
			"callModalities": kinds(camera, screen, l.theirs), "sender": l.from, "links": obj{"mediaAcknowledgement": l.callback("call", "mediaAcknowledgement")},
			"clientContentForMediaController": l.mediaControl(), "mediaContent": l.content(sdp)}}, nil)
		if err == nil {
			l.keep(linksIn(raw))
		}
		if err == nil && !direct && !goesOn {
			err = l.reoffer(ctx, leg, servers)
		}
		return err
	}
	return errNoAudio
}

// inGroup starts the video of a call through the mixer, once it answered.
func (l *line) inGroup(ctx context.Context, leg *huddle.Leg) {
	if l.direct || !l.shape.video() {
		return
	}
	l.mu.Lock()
	l.told.once, l.told.camera, l.told.screen, l.told.over = false, false, false, nil
	l.mu.Unlock()
	l.seated(l.theirs)
	if err := l.tellMixer(ctx, leg); err != nil {
		l.logf("aviso de vídeo: %v", err)
	}
}

// reoffer moves the call to the mixer.
func (l *line) reoffer(ctx context.Context, leg *huddle.Leg, servers []huddle.ICEServer) error {
	offer, err := leg.Offer(ctx, servers, false, mixerSeats)
	if err != nil {
		return err
	}
	shape := offered(leg.Mids())
	sdp, err := teamsSDP(offer, false, shape, "", false)
	if err != nil {
		leg.Unoffer()
		return err
	}
	media := l.content(sdp)
	media["mediaDescriptions"], media["newOffer"] = obj{"descriptions": []any{}, "requestId": 1}, true
	replays := func(now bool) (was bool) {
		l.mu.Lock()
		defer l.mu.Unlock()
		was, l.replayed = l.replayed, now
		return was
	}
	was := replays(true)
	if err := l.post(ctx, "áudio do grupo", "POST", l.link("mediaRenegotiation"), obj{"mediaNegotiation": obj{
		"callModalities": []string{"Audio"}, "sender": l.from, "links": l.offers(), "mediaContent": media}}, nil); err != nil {
		replays(was)
		leg.Unoffer() // the one there is may still come back
		return err
	}
	l.direct, l.shape, l.theirs = false, shape, ""
	l.screenTaken(leg) // the camera goes along
	return nil
}

// screenTaken is somebody else showing their screen in place of the viewer's.
func (l *line) screenTaken(leg *huddle.Leg) {
	leg.ScreenTaken()
	go l.b.tellDevice()
}

func (l *line) Renegotiate() error {
	err := l.change("video", 25*time.Second)
	l.mu.Lock()
	leg := l.side
	l.mu.Unlock()
	if leg != nil {
		_, screen := leg.Sends()
		l.mu.Lock()
		l.shows = screen && (err == nil || l.shows)
		l.mu.Unlock()
		go l.b.tellDevice()
	}
	return err
}

// sayAgain offers what there is once more, for the addresses in it. Whatever
// the viewer changes meanwhile takes its place.
func (l *line) sayAgain() error { return l.change("addresses", againIn) }

// change has Run make an offer, and waits for what becomes of it: the viewer's
// "video", or one that gives way to that.
func (l *line) change(what string, most time.Duration) error {
	done, minor := make(chan error, 1), what != "video"
	l.mu.Lock()
	before := l.waiting
	busy := before != nil && what != "restart" && (minor || !l.minor)
	if !busy {
		l.waiting, l.minor = done, minor
	}
	l.mu.Unlock()
	if busy {
		return errVideoCrossed()
	}
	if before != nil {
		before <- errVideoCrossed()
	}
	select {
	case l.events <- callEvent{scope: "own", name: map[bool]string{true: "restart", false: "video"}[what == "restart"]}:
	default:
		l.gaveUp(done)
		return errVideoRefused()
	}
	select {
	case err := <-done:
		return err
	case <-time.After(most):
		l.gaveUp(done)
		return errVideoRefused()
	}
}

func (l *line) gaveUp(done chan error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.waiting == done {
		l.waiting = nil
	}
}

// begun says that the offer of whoever waits is being made.
func (l *line) begun() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sent = l.waiting
}

// settled takes whoever waits for what became of the last offer. Someone whose
// own is still to be made goes on waiting.
func (l *line) settled() chan error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.waiting != l.sent {
		return nil
	}
	done := l.waiting
	l.waiting, l.sent = nil, nil
	return done
}

// answered takes whoever waits, their offer made or not.
func (l *line) answered() chan error {
	l.mu.Lock()
	defer l.mu.Unlock()
	done := l.waiting
	l.waiting = nil
	return done
}

// changeVideo offers what the viewer sends now, on the connection there is.
func (l *line) changeVideo(ctx context.Context, leg *huddle.Leg, restart bool) error {
	if !l.direct {
		return l.tellMixer(ctx, leg)
	}
	make := leg.Reoffer
	if restart {
		make = leg.Restart
	}
	offer, err := make(ctx)
	if err != nil {
		return err
	}
	sdp, err := teamsSDP(offer, true, l.shape, l.theirs, false)
	if err != nil {
		return err
	}
	camera, screen := leg.Sends()
	media := l.content(sdp)
	media["requiredFeatures"], media["newOffer"] = "nonByPass", false
	return l.post(ctx, "vídeo", "POST", l.link("mediaRenegotiation"), obj{"mediaNegotiation": obj{
		"callModalities": kinds(camera, screen, l.theirs), "sender": l.from, "links": l.offers(), "mediaContent": media}}, nil)
}

// register tells Teams where we are now, and that we still are: the call's
// events go to the address of the calls' socket, which another network
// changes.
func (l *line) register(ctx context.Context) error {
	if l.link("callLeg") == "" {
		return nil // some calls have no such address
	}
	err := l.post(ctx, "manter chamada", "POST", l.link("callLeg"), obj{"callParticipantUpdate": obj{
		"links": l.callbacks("call", "mediaAcknowledgement", "rejection", "acknowledgement", "mediaRenegotiation", "replacement", "progress", "mediaAnswer",
			"newMediaOffer", "redirection", "balanceUpdate", "acceptance", "controlVideoStreaming", "dominantSpeakerInfo", "csrcInfo", "end", "retargetCompletion",
			"transfer", "transferAcceptance", "transferCompletion", "holdCompletion", "resumeCompletion", "updateMediaDescriptions", "monitorCompletion", "updateCallStateCompletion"),
		"clientContentForMediaController": l.mediaControl()}}, nil)
	if err != nil {
		return err
	}
	if u := l.link("notificationLinks"); u != "" { // without it only who comes and goes is missed
		req := l.conversationRequest()
		_ = l.post(ctx, "manter conversa", "POST", u, obj{"participants": obj{"from": l.from}, "roster": req["roster"], "links": req["links"]}, nil)
	}
	return nil
}

// gone reports Teams saying that there is no such call.
func gone(err error) bool {
	var s statusError
	return errors.As(err, &s) && (s.status == 404 || s.status == 410)
}

// reached reports Teams having heard us, whatever it said of it: an offer gets
// there too. Not when it is who asks, or how often, that it won't have.
func reached(err error) bool {
	var s statusError
	return err == nil || errors.As(err, &s) && s.status >= 400 && s.status < 500 && !slices.Contains([]int{401, 407, 408, 429}, s.status)
}

// mostTries is how often Teams is told of an address it doesn't take. The next
// address, or the next ten minutes, start anew.
const mostTries = 5

// addEcho brings Teams' echo service into a test call, through the viewer's
// chat with it.
func (l *line) addEcho(ctx context.Context) error {
	group := any(nil)
	self, bot := strings.TrimPrefix(l.b.tenant.Self, "8:orgid:"), strings.TrimPrefix(echoBot, "28:")
	for _, conv := range []string{"19:" + self + "_" + bot + "@unq.gbl.spaces", "19:" + bot + "_" + self + "@unq.gbl.spaces"} {
		if _, err := l.b.remote.members(ctx, conv); err == nil {
			group = obj{"threadId": conv, "messageId": nil}
			break
		}
	}
	if group == nil { // Teams makes it on the first test call
		if err := l.post(ctx, "conversa de teste", "POST", l.b.remote.chat+"/v1/threads", obj{
			"members":    []obj{{"id": l.b.tenant.Self, "role": "Admin"}, {"id": echoBot, "role": "Admin"}},
			"properties": obj{"threadType": "chat", "fixedRoster": true, "uniquerosterthread": true, "chatFilesIndexId": "2"}}, nil); err != nil {
			return err
		}
		group = obj{"threadId": "19:" + self + "_" + bot + "@unq.gbl.spaces", "messageId": nil}
	}
	return l.post(ctx, "chamada de teste", "POST", l.link("addParticipantAndModality"), obj{
		"disableUnmute": false, "participants": obj{"from": l.from, "to": []obj{{"id": echoBot, "participantId": uuid()}}}, "participantInvitationData": obj{},
		"replacementDetails": nil, "groupContext": nil, "groupChat": group, "links": l.callbacks("conversation", "addParticipantSuccess", "addParticipantFailure")}, nil)
}

func (l *line) hangup(ctx context.Context, accepted bool) {
	end := obj{"code": 0, "subCode": 0, "phrase": "CallEndReasonLocalUserInitiated", "resultCategories": []string{"Success"}}
	if !accepted {
		end = obj{"code": 487, "subCode": 0, "phrase": "CallEndReasonLocalUserInitiated"}
	}
	left := false
	if u := l.link("leave"); u != "" {
		left = nil == l.post(ctx, "desligar", "POST", u, obj{"participants": obj{"from": l.from},
			"conversationTransactionEnd": obj{"reason": "noError", "code": 0, "phrase": "ConversationEndNoModalityConnected"}, "callTransactionEnd": end}, nil)
	}
	if u := l.link("callLeg"); u != "" && accepted && !left {
		_ = l.post(ctx, "encerrar áudio", "DELETE", u, obj{"callEnd": end}, nil)
	}
}

// SetMuted implements huddle.Line: the others see the microphone's state.
func (l *line) SetMuted(muted bool) {
	l.mu.Lock()
	l.seq++
	seq, up := l.seq, l.up
	l.mu.Unlock()
	if !muted {
		if !l.unmute() {
			return // it is off again, which is told already
		}
		l.mu.Lock()
		late := l.seq != seq // they turned it off meanwhile
		l.mu.Unlock()
		if late {
			return
		}
	}
	if u := l.link("updateEndpointState"); up && u != "" {
		_ = l.post(l.b.ctx, "microfone", "POST", u, obj{"from": l.from, "endpointState": endpointState(seq, muted)}, nil)
	}
}

func (l *line) connected(leg *huddle.Leg, by string) {
	l.mu.Lock()
	l.up, l.side = true, leg
	if by != "" && by != l.b.tenant.Self {
		l.people[by] = huddle.LinePerson{User: l.b.userID(by)}
	}
	l.mu.Unlock()
	go l.b.tellDevice()
	leg.Connected()
	l.tell(leg)
	l.show("sh_room_join", false)
	go l.raiseWaiting(leg)
}

// around is who else is in the call, and whether the viewer got to know: one that others
// are in may not have let them in.
func (l *line) around() (who []string, been bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, p := range l.people {
		who = append(who, p.User)
	}
	slices.Sort(who)
	return who, l.up || l.goes == ""
}

func (l *line) tell(leg *huddle.Leg) {
	l.mu.Lock()
	who := make([]huddle.LinePerson, 0, len(l.people))
	for _, p := range l.people {
		who = append(who, p)
	}
	l.mu.Unlock()
	leg.People(who)
}

// roster takes who came and went.
func (l *line) roster(leg *huddle.Leg, raw json.RawMessage) {
	type person struct {
		State   string `json:"state"`
		Details struct {
			Name string `json:"displayName"`
		} `json:"details"`
		Role      string          `json:"meetingRole"`
		Roles     []string        `json:"meetingRoles"`
		Published json.RawMessage `json:"publishedStates"`
		Endpoints map[string]struct {
			State struct {
				Muted bool `json:"isMuted"`
				State struct {
					Muted bool `json:"isMuted"`
				} `json:"state"`
			} `json:"endpointState"`
			Lobby json.RawMessage `json:"lobby"`
			Call  struct {
				Streams []struct {
					Type      string  `json:"type"`
					Label     string  `json:"label"`
					Direction string  `json:"direction"`
					Source    flexInt `json:"sourceId"`
					Muted     *bool   `json:"serverMuted"`
				} `json:"mediaStreams"`
				MuteVersion flexInt `json:"serverMuteVersion"`
			} `json:"call"`
		} `json:"endpoints"`
	}
	var r struct {
		Type         string             `json:"type"`
		Participants map[string]*person `json:"participants"`
		Roster       *struct {
			Type         string             `json:"type"`
			Participants map[string]*person `json:"participants"`
		} `json:"roster"`
		Links   map[string]any `json:"links"`
		Meeting *meetingRules  `json:"meetingDetails"`
	}
	if json.Unmarshal(raw, &r) != nil {
		return
	}
	if r.Roster != nil {
		r.Type, r.Participants = r.Roster.Type, r.Roster.Participants
	}
	l.rules(r.Meeting)
	l.opened(r.Links)
	defer l.knocking(leg)
	if len(r.Participants) == 0 {
		return
	}
	if own := r.Participants[l.b.tenant.Self]; own != nil {
		l.ownHand(leg, own.Published)
		me, _ := l.from["endpointId"].(string)
		for id, e := range own.Endpoints {
			for _, s := range e.Call.Streams {
				if s.Type == "audio" && s.Muted != nil && l.ownDevice(strings.EqualFold(id, me), len(own.Endpoints)) {
					l.ownMute(leg, *s.Muted, int(e.Call.MuteVersion))
				}
			}
		}
	}
	l.mu.Lock()
	if own := r.Participants[l.b.tenant.Self]; own != nil {
		l.standing(own.Role, own.Roles)
	}
	for mri, p := range r.Participants {
		if mri == l.b.tenant.Self {
			continue
		}
		if p == nil || p.State == "inactive" || p.State != "active" && len(p.Endpoints) == 0 {
			if p == nil || p.State == "inactive" {
				delete(l.people, mri)
				delete(l.pics, mri)
				l.at(mri, false, false)
			}
			continue
		}
		waits, in := false, false // in the lobby, or in the call
		for _, e := range p.Endpoints {
			waits = waits || len(e.Lobby) > 0 && string(e.Lobby) != "null" && len(e.Call.Streams) == 0
			in = in || len(e.Call.Streams) > 0
		}
		if !waits && !in && slices.Contains(l.door.knocks, mri) { // it is about something else
			continue
		}
		name := p.Details.Name
		if l.echo && name == "" {
			name = tr("Teste de som")
		}
		l.b.meet(mri, name)
		l.at(mri, waits, !waits)
		if waits {
			delete(l.people, mri)
			delete(l.pics, mri)
			continue
		}
		who := huddle.LinePerson{User: l.b.userID(mri)}
		if hand, up := handOf(p.Published); up {
			who.Hand = max(1, int64(hand.Rank))
		}
		pic, streams := picture{}, false
		for _, e := range p.Endpoints {
			who.Muted = e.State.Muted || e.State.State.Muted
			for _, s := range e.Call.Streams {
				streams = true
				sends := s.Direction == "sendrecv" || s.Direction == "sendonly"
				kind := s.Type
				if s.Label == labelScreen || kind == "x"+labelScreen {
					kind = labelScreen
				}
				if kind == "audio" && s.Muted != nil && *s.Muted {
					who.Muted = true
				}
				switch {
				case s.Source <= 0:
				case kind == "audio":
					who.Source = uint32(s.Source)
				case kind == "video" && sends:
					pic.camera = uint32(s.Source)
				case kind == labelScreen && sends:
					pic.screen = uint32(s.Source)
				}
			}
		}
		if streams {
			l.pics[mri] = pic
		} else { // an update about something else
			who.Source = l.people[mri].Source
		}
		l.people[mri] = who
		delete(l.asked, mri)
	}
	n := len(l.people)
	_, echo := l.people[echoBot]
	done := l.echo && l.echoed && !echo
	l.echoed = echo
	l.mu.Unlock()
	l.logf("%d pessoa(s) além de você", n)
	if done { // it said back what it heard, and left
		select {
		case l.events <- callEvent{scope: "own", name: "tested"}:
		default:
		}
	}
	l.tell(leg)
	if !l.direct && l.overtaken() {
		l.screenTaken(leg)
		if err := l.tellMixer(l.b.ctx, leg); err != nil {
			l.logf("aviso de vídeo: %v", err)
		}
	}
	l.look()
	l.show("sh_room_join", false)
}

// show tells the interface about the huddle.
func (l *line) show(event string, ended bool) {
	if l.echo {
		return
	}
	who, invites := []string{demo.SelfID}, l.rung()
	l.mu.Lock()
	for _, p := range l.people {
		who = append(who, p.User)
	}
	up := l.up
	l.over = l.over || ended
	l.mu.Unlock()
	if !up && l.meet == nil && l.into == "" {
		to, _ := l.others()
		for _, p := range to {
			invites[l.b.userID(p["id"].(string))] = "pending"
		}
	}
	room := roomOf(l.ch, l.room)
	room["participants"], room["last_invite_status_by_user"] = who, invites
	if ended {
		room["participants"], room["has_ended"], room["date_end"] = []string{}, true, time.Now().Unix()
	}
	l.b.sess.World.Push(map[string]any{"type": event, "user": demo.SelfID, "room": room, "huddle": room})
	if l.meet != nil || !strings.HasPrefix(l.ch, "D") { // Teams writes about a group's
		return
	}
	by, start := demo.SelfID, l.room
	if l.in != nil {
		by, start = l.b.userID(l.in.Caller), l.in.at
	}
	l.b.going(l.ch, by, start, who, up, ended)
}

func roomOf(ch string, start time.Time) obj {
	return obj{"id": slackID("R", ch), "name": "", "created_by": demo.SelfID, "date_start": start.Unix(), "date_end": 0, "has_ended": false,
		"channels": []string{ch}, "is_dm_call": strings.HasPrefix(ch, "D"), "media_backend_type": "free_willy", "participant_history": []string{demo.SelfID}}
}

// callable reports a conversation whose call can stay in the app: a chat, or a
// meeting for who chose so. Another meeting opens on Teams web.
func (b *Bridge) callable(ch string) bool {
	b.ringing.mu.Lock()
	ringing, line := b.ringing.ch == ch, b.ringing.line
	b.ringing.mu.Unlock()
	if ringing {
		return line != nil
	}
	if b.yours(ch) { // with no socket it says so, there is nothing to open on Teams web
		return b.remote != nil && b.remote.write
	}
	b.lines.mu.Lock()
	up := b.lines.base != "" // down for a moment, the call waits for it
	b.lines.mu.Unlock()
	if _, ok := b.meeting(ch); ok {
		return up && b.remote.write
	}
	if u, on := b.underway(ch); on {
		return up && b.remote.write && u.at != "" && (!u.meets() || b.MeetingsHere())
	}
	b.umu.RLock()
	defer b.umu.RUnlock()
	n := len(b.members[ch])
	return up && b.remote.write && b.joins[ch] == "" && !strings.HasPrefix(ch, "C") && n >= 2 && n <= 20
}

// join answers rooms.join: with a room whose sound this app carries, or not
// at all when the call opens on Teams web.
func (b *Bridge) join(ch string) map[string]any {
	if !b.callable(ch) {
		go b.onCall(ch)
		return nil
	}
	room := roomOf(ch, time.Now())
	room["participants"] = []string{demo.SelfID}
	b.ringing.mu.Lock()
	answering := b.ringing.ch == ch
	b.ringing.mu.Unlock()
	on := b.enters(ch)
	if _, meets := b.meeting(ch); !answering && !meets && !on {
		to, _ := (&line{b: b, ch: ch}).others()
		invites := map[string]string{}
		for _, p := range to {
			invites[b.userID(p["id"].(string))] = "pending"
		}
		room["last_invite_status_by_user"] = invites
	}
	return map[string]any{"huddle": room, "room": room, "canvas": obj{}, "call": obj{"call_id": room["id"], "free_willy": obj{
		"meeting":  obj{"MeetingId": room["id"], "MediaPlacement": obj{"SignalingUrl": huddle.LineScheme + ch}},
		"attendee": obj{"AttendeeId": "self", "JoinToken": "line"}}}}
}

// callPush takes what the calls' socket brings about a call going on, and
// says what to answer. It must not block.
func (b *Bridge) callPush(e liveEvent) (reply string, mine bool) {
	rest, ok := strings.CutPrefix(e.Path, callAgent)
	if !ok {
		return "", false
	}
	p := strings.Split(strings.Trim(rest, "/"), "/")
	if len(p) != 4 {
		return "", true
	}
	b.lines.mu.Lock()
	l := b.lines.on[p[0]]
	b.lines.mu.Unlock()
	if l == nil {
		return "", true
	}
	if p[2] == "call" && p[3] == "acceptance" {
		raw, _ := json.Marshal(obj{"callAcceptanceAcknowledgement": obj{"links": l.acceptanceLinks()}})
		reply = string(raw)
	}
	body := []byte(e.Body)
	if strings.EqualFold(e.Encoding, "gzip") {
		if raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(e.Body)); err == nil {
			body = inflate(raw)
		}
	}
	select {
	case l.events <- callEvent{p[2], p[3], body, p[1]}:
	default:
	}
	return reply, true
}

// These are shown, in the language of the moment.
func errNoSocket() error {
	return &huddle.CallError{Title: tr("O huddle não foi completado"), Text: tr("O Tack perdeu o contato com o Teams bem na hora. Ele já está reconectando: tente de novo em alguns segundos.")}
}
func errVideoRefused() error { return errors.New(tr("o Teams não aceitou o vídeo neste huddle")) }
func errVideoCrossed() error {
	return crossed{errors.New(tr("a outra pessoa mudou o vídeo ao mesmo tempo: tente de novo"))}
}

type crossed struct{ error }

func (crossed) Is(target error) bool { return target == huddle.ErrCrossed }

func errNoSound() error {
	return &huddle.CallError{Title: tr("O som não conectou"), Text: tr("O caminho do som entre os dois lados não abriu ou caiu. Tente de novo. Se repetir, uma das redes pode estar bloqueando.")}
}
