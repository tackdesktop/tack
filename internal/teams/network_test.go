package teams

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/huddle"
)

const socketAt = `{"channel":"endpoint","endpointId":"e1","trouterUri":"https://x.trouter.teams.microsoft.com:3443/v4/f/%s//unifiedPresenceService"}`

// away is a huddle with someone, on a network that can be cut.
type away struct {
	t     *testing.T
	p     *callee
	page  *fakePage
	l     *line
	s     *huddle.Session
	card  *ear
	ended chan error
	no    atomic.Bool  // Teams can't be reached either
	over  atomic.Bool  // it says that there is no such call
	leg   atomic.Int32 // what it says to being told where we are, if not yes
}

func newAway(t *testing.T, how ...func(*away)) *away {
	b, page, _ := serveRemoteAs(t, true)
	a := &away{t: t, p: newCallee(t, b), page: page, card: &ear{stop: make(chan struct{})}, ended: make(chan error, 1)}
	if a.p.wire.PacketConn == nil {
		t.Skip("no network here")
	}
	page.mu.Lock()
	page.hook = func(method, u, body string, binary bool) (int, string) {
		switch {
		case !strings.HasPrefix(u, personAt) || u == personAt+"leave":
		case a.no.Load():
			return 503, "{}"
		case a.over.Load():
			return 404, "{}"
		case u == personAt+"leg" && a.leg.Load() != 0:
			return int(a.leg.Load()), "{}"
		}
		return a.p.hook(method, u, body, binary)
	}
	page.mu.Unlock()
	b.rung(strings.Replace(socketAt, "%s", "abc", 1))
	dm := b.byConv[chatID]
	a.l = b.newLine(dm)
	for _, f := range how {
		f(a)
	}
	s, err := huddle.Join(context.Background(), huddle.Options{Client: roomCaller{}, SelfID: demo.SelfID, Device: a.card,
		Line: func(string) huddle.Line { return a.l }, OnEnd: func(err error) { a.ended <- err }, Logf: t.Logf}, dm)
	if err != nil {
		t.Fatal(err)
	}
	a.s = s
	t.Cleanup(s.Leave)
	p := a.p
	eventually(t, "nobody was called", func() bool { p.mu.Lock(); defer p.mu.Unlock(); return p.offer != "" })
	p.push("acceptance", obj{"callAcceptance": obj{"links": obj{"mediaRenegotiation": personAt + "change", "callLeg": personAt + "leg"},
		"acceptedBy": obj{"id": "8:orgid:ana"}, "mediaContent": obj{"blob": p.takes(p.offer), "fromMixer": false}}})
	a.until("not connected", 10*time.Second, func() bool { return s.State().Phase == huddle.Connected })
	a.heard("at first")
	return a
}

func (a *away) until(what string, most time.Duration, ok func() bool) {
	a.t.Helper()
	for end := time.Now().Add(most); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			a.t.Fatal(what)
		}
	}
}

func (a *away) posts(what string) (n int) {
	a.p.mu.Lock()
	defer a.p.mu.Unlock()
	for _, x := range a.p.posts {
		if x == what {
			n++
		}
	}
	return n
}

func (a *away) heard(when string) {
	a.t.Helper()
	var us, them float64
	for range 12 {
		take(&a.card.mu, &a.card.pcm)
		take(&a.p.mu, &a.p.pcm)
		time.Sleep(500 * time.Millisecond)
		them, _ = toneIn(take(&a.card.mu, &a.card.pcm), theirHz)
		us, _ = toneIn(take(&a.p.mu, &a.p.pcm), ourHz)
		if us > -30 && them > -30 {
			return
		}
	}
	a.t.Fatalf("%s: we hear %.0f dB of them, and they %.0f of us", when, them, us)
}

func (a *away) end(most time.Duration) error {
	a.t.Helper()
	select {
	case err := <-a.ended:
		if a.posts("leave") == 0 {
			a.t.Error("Teams isn't told that we left")
		}
		return err
	case <-time.After(most):
		a.t.Fatal("it goes on with nobody there")
	}
	return nil
}

// The computer goes to another network in the middle of a huddle: Teams learns
// where we are now, and the sound finds another way.
func TestHuddleOnAnotherNetwork(t *testing.T) {
	t.Parallel()
	a := newAway(t)
	a.no.Store(true) // for a moment there is no network at all
	a.p.wire.cut.Store(true)
	a.l.b.rung(strings.Replace(socketAt, "%s", "def", 1))
	a.until("the huddle doesn't say that the sound went", 12*time.Second, func() bool { return a.s.State().Phase == huddle.Reconnecting })
	if a.posts("change") > 0 {
		t.Error("it gave up its way before anybody could hear of another")
	}
	a.no.Store(false)
	a.until("Teams isn't told where we are", 8*time.Second, func() bool { return a.posts("leg") > 0 })
	if body := lastBody(a.page, personAt+"leg"); !strings.Contains(body, "/f/def/") || strings.Contains(body, "/f/abc/") || !strings.Contains(body, "mediaRenegotiation") {
		t.Errorf("it is told %s", body)
	}
	a.until("it looks for no other way", 12*time.Second, func() bool { return a.posts("change") > 0 })
	a.p.wire.cut.Store(false)
	var again struct {
		Is struct {
			Media struct{ Blob string } `json:"mediaContent"`
		} `json:"mediaNegotiation"`
	}
	if err := json.Unmarshal([]byte(lastBody(a.page, personAt+"change")), &again); err != nil {
		t.Fatal(err)
	}
	if sdp := again.Is.Media.Blob; whose(sdp) == whose(a.p.offer) || addresses(sdp) == "nenhum" {
		t.Errorf("the same way again, with %s", addresses(sdp))
	}
	a.heard("another way")
	a.until("the huddle doesn't say that it is back", 3*time.Second, func() bool { return a.s.State().Phase == huddle.Connected })
}

// A network that is gone for a moment and comes back is left alone.
func TestHuddleComesBackByItself(t *testing.T) {
	t.Parallel()
	a := newAway(t)
	a.p.wire.cut.Store(true)
	a.until("the huddle doesn't say that the sound went", 12*time.Second, func() bool { return a.s.State().Phase == huddle.Reconnecting })
	a.p.wire.cut.Store(false)
	a.heard("the network is back")
	if n := a.posts("change"); n > 0 {
		t.Errorf("it looked for another way %d times", n)
	}
	a.over.Store(true) // they hang up, and nobody tells us: their connection's goodbye can be lost
	_ = a.p.pc.Close()
	if err := a.end(30 * time.Second); err != nil {
		t.Errorf("it ended with %v", err)
	}
}

// The call is over by the time our network is back.
func TestHuddleOverMeanwhile(t *testing.T) {
	t.Parallel()
	a := newAway(t)
	a.over.Store(true)
	a.p.wire.cut.Store(true)
	if err := a.end(25 * time.Second); err != nil {
		t.Errorf("it ended with %v", err)
	}
	if n := a.posts("change"); n > 0 {
		t.Errorf("it looked for another way %d times", n)
	}
}

// We called, and it is the other person's computer that goes to another network:
// what we ask for doesn't get there, and what they ask for is answered. When
// they are a Tack too, ours goes first, and theirs only waits for it.
func TestTheyGoToAnotherNetwork(t *testing.T) {
	for name, tack := range map[string]bool{"Teams": false, "Tack": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var waited atomic.Bool
			a := newAway(t, func(a *away) {
				a.l.tack = func(string) bool { return tack }
				a.l.trace = func(s string) {
					if strings.Contains(s, "o nosso vai primeiro") {
						waited.Store(true)
					}
				}
			})
			a.p.mu.Lock()
			a.p.deaf = true
			a.p.mu.Unlock()
			a.p.wire.cut.Store(true)
			a.until("we look for no other way", 25*time.Second, func() bool { return a.posts("change") > 0 })
			a.p.wire.cut.Store(false)
			asked := time.Now()
			a.p.offers(&webrtc.OfferOptions{ICERestart: true})
			if took := time.Since(asked); waited.Load() != tack || took > 15*time.Second { // gathering the addresses takes four when no relay answers
				t.Errorf("answered after %v, once ours had its turn: %v", took, waited.Load())
			}
			a.heard("the way they asked for")
			if n := a.posts("change"); n != 1 {
				t.Errorf("we asked for %d ways", n)
			}
		})
	}
}

// Teams doesn't take what it is told of us, and that is no reason to look for
// no other way, nor to repeat it all the time.
func TestTeamsWontBeTold(t *testing.T) {
	t.Parallel()
	a := newAway(t)
	a.leg.Store(400)
	a.l.b.rung(strings.Replace(socketAt, "%s", "def", 1)) // there is sound
	time.Sleep(12 * time.Second)
	if n := len(bodies(a.page, personAt+"leg")); n < 2 || n > 3 {
		t.Errorf("in twelve seconds Teams was told %d times", n)
	}
	a.p.wire.cut.Store(true)
	a.until("it looks for no other way", 25*time.Second, func() bool { return a.posts("change") > 0 })
	a.p.wire.cut.Store(false)
	a.heard("another way")
}

// Teams knows no such address while there is sound: it is an old one, and says
// nothing about the call when the sound goes.
func TestOldAddressIsNoEnd(t *testing.T) {
	t.Parallel()
	a := newAway(t)
	a.leg.Store(404)
	a.l.b.rung(strings.Replace(socketAt, "%s", "def", 1))
	a.until("Teams isn't told where we are", 5*time.Second, func() bool { return len(bodies(a.page, personAt+"leg")) > 0 })
	time.Sleep(2500 * time.Millisecond) // they are still heard
	a.p.wire.cut.Store(true)
	a.until("it looks for no other way", 25*time.Second, func() bool { return a.posts("change") > 0 })
	a.p.wire.cut.Store(false)
	a.heard("another way")
}

// The computer slept, and they hung up meanwhile. The connection still looks
// fine when Teams says that there is no such call: without sound that is no old
// address.
func TestHuddleOverWhileAsleep(t *testing.T) {
	t.Parallel()
	a := newAway(t)
	a.p.wire.cut.Store(true)
	time.Sleep(300 * time.Millisecond) // what was on its way
	a.over.Store(true)
	a.l.b.rung(strings.Replace(socketAt, "%s", "def", 1))
	a.until("Teams isn't told where we are", 3*time.Second, func() bool { return len(bodies(a.page, personAt+"leg")) > 0 })
	if p := a.s.State().Phase; p != huddle.Connected {
		t.Skipf("%v already", p)
	}
	if err := a.end(20 * time.Second); err != nil {
		t.Errorf("it ended with %v", err)
	}
	if n := len(bodies(a.page, personAt+"change")); n > 0 {
		t.Errorf("it looked for another way %d times", n)
	}
}

// Teams knew an old address only, and then they hang up while the network is
// away: the offer isn't taken either, and that is the end.
func TestOldAddressAndOver(t *testing.T) {
	t.Parallel()
	a := newAway(t)
	a.leg.Store(404)
	a.l.b.rung(strings.Replace(socketAt, "%s", "def", 1))
	a.until("Teams isn't told where we are", 5*time.Second, func() bool { return len(bodies(a.page, personAt+"leg")) > 0 })
	time.Sleep(2500 * time.Millisecond) // they are still heard
	a.over.Store(true)
	a.p.wire.cut.Store(true)
	if err := a.end(25 * time.Second); err != nil {
		t.Errorf("it ended with %v", err)
	}
	if n := len(bodies(a.page, personAt+"change")); n != 1 {
		t.Errorf("it looked for another way %d times", n)
	}
}

// The address changes while Teams is being told of the one before.
func TestToldOfTheLastAddress(t *testing.T) {
	t.Parallel()
	hold, in := make(chan struct{}), make(chan struct{}, 8)
	a := newAway(t)
	a.page.mu.Lock()
	hook, first := a.page.hook, true
	a.page.hook = func(method, u, body string, binary bool) (int, string) {
		if u == personAt+"leg" && first {
			first = false
			in <- struct{}{}
			<-hold
		}
		return hook(method, u, body, binary)
	}
	a.page.mu.Unlock()
	a.l.b.rung(strings.Replace(socketAt, "%s", "def", 1))
	<-in
	a.l.b.rung(strings.Replace(socketAt, "%s", "ghi", 1))
	time.Sleep(100 * time.Millisecond)
	close(hold)
	a.until("Teams knows the address before", 5*time.Second, func() bool { return strings.Contains(lastBody(a.page, personAt+"leg"), "/f/ghi/") })
}

// Both turn their cameras on at once: Teams' own refuses ours for the moment,
// and that is no refusal of the camera.
func TestOffersThatAreRefused(t *testing.T) {
	t.Parallel()
	a := newAway(t)
	for _, c := range []struct {
		code    int
		crossed bool
	}{{491, true}, {488, false}} {
		a.p.mu.Lock()
		a.p.refuse = c.code
		a.p.mu.Unlock()
		if err := a.l.Renegotiate(); err == nil || errors.Is(err, huddle.ErrCrossed) != c.crossed {
			t.Errorf("refused with %d: %v", c.code, err)
		}
	}
	if err := a.l.Renegotiate(); err != nil {
		t.Errorf("the next one: %v", err)
	}
	// one of theirs that can't be answered is refused, or they wait for ever
	a.p.tell("mediaRenegotiation", obj{"mediaNegotiation": obj{"links": obj{"mediaAnswer": personAt + "answer", "rejection": personAt + "no"},
		"mediaContent": obj{"blob": "v=0\r\no=- 1 1 IN IP4 0.0.0.0\r\ns=-\r\nt=0 0\r\n"}}})
	a.until("it isn't refused", 5*time.Second, func() bool { return a.posts("no") == 1 })
	if body := lastBody(a.page, personAt+"no"); !strings.Contains(body, `"code":488`) {
		t.Errorf("refused with %s", body)
	}
	a.heard("after all that")
}

// The call's addresses change with its connection: Teams says so in an offer,
// or as it takes our answer to one.
func TestAddressesOfTheCall(t *testing.T) {
	t.Parallel()
	a := newAway(t)
	told := func(what, at string) {
		t.Helper()
		a.l.b.rung(strings.Replace(socketAt, "%s", what, 1))
		a.until(what+": Teams isn't told where we are, at the call's address", 5*time.Second, func() bool { return a.posts(at) > 0 })
	}
	a.p.tell("mediaAcknowledgement", obj{"mediaAcknowledgement": obj{"links": obj{"callLeg": personAt + "leg2"}}})
	told("def", "leg2")
	a.p.mu.Lock()
	a.p.more = obj{"callLeg": personAt + "leg3"}
	a.p.mu.Unlock()
	a.p.offers(nil)
	time.Sleep(200 * time.Millisecond) // our answer is through
	told("ghi", "leg3")
	a.p.mu.Lock()
	a.p.more, a.p.beside = nil, obj{"callLeg": obj{"href": personAt + "leg4"}}
	a.p.mu.Unlock()
	a.p.offers(nil)
	time.Sleep(200 * time.Millisecond)
	told("jkl", "leg4")
	if a.posts("leg") > 0 {
		t.Error("the address before was told, too")
	}
	a.heard("after all that")
}

// Teams doesn't know the address any more that it was just told at, and has
// said by then where the call is now: that is no end.
func TestCallMovedWhileItWasTold(t *testing.T) {
	t.Parallel()
	a := newAway(t)
	hold, in := make(chan struct{}), make(chan struct{}, 1)
	var once sync.Once
	a.page.mu.Lock()
	hook := a.page.hook
	a.page.hook = func(method, u, body string, binary bool) (int, string) {
		if u == personAt+"leg" {
			once.Do(func() { in <- struct{}{}; <-hold })
			return 404, "{}"
		}
		return hook(method, u, body, binary)
	}
	a.page.mu.Unlock()
	a.p.wire.cut.Store(true)
	select {
	case <-in:
	case <-time.After(25 * time.Second):
		t.Fatal("Teams isn't told where we are")
	}
	a.p.tell("mediaAcknowledgement", obj{"links": obj{"callLeg": personAt + "leg2"}, "mediaAcknowledgement": obj{}})
	close(hold)
	a.until("Teams isn't told at the call's address", 10*time.Second, func() bool { return a.posts("leg2") > 0 })
	a.p.wire.cut.Store(false)
	a.heard("the call goes on")
}

func TestLinksIn(t *testing.T) {
	for raw, want := range map[string]string{
		`{"links":null,"mediaNegotiation":{"links":{"callLeg":"in","mediaAnswer":"x"}}}`:                 "in",
		`{"links":{"callLeg":{"href":"beside"}},"mediaNegotiation":{"links":null}}`:                      "beside",
		`{"links":{"callLeg":"beside"},"mediaNegotiation":{"links":{"callLeg":"in"}}}`:                   "in",
		`{"mediaNegotiation":{"links":{"mediaAnswer":"x"}},"participant":{"links":{"leave":"y"}},"n":7}`: "",
		`{"mediaAcknowledgement":null}`: "", `null`: "", `[]`: "", ``: "",
	} {
		got := linksIn(json.RawMessage(raw))
		if linkOf(got["callLeg"]) != want || got["leave"] != nil || got["mediaAnswer"] != nil {
			t.Errorf("%s: %v", raw, got)
		}
	}
}

// Teams doesn't know the call's address, and says so once an offer of theirs
// was answered: they are there.
func TestTheyAskWhileTeamsIsTold(t *testing.T) {
	t.Parallel()
	a := newAway(t)
	hold, in := make(chan struct{}), make(chan struct{}, 1)
	var once sync.Once
	var asked atomic.Int32
	a.page.mu.Lock()
	hook := a.page.hook
	a.page.hook = func(method, u, body string, binary bool) (int, string) {
		if u == personAt+"leg" && asked.Add(1) == 1 {
			once.Do(func() { in <- struct{}{}; <-hold })
			return 404, "{}"
		}
		return hook(method, u, body, binary)
	}
	a.page.mu.Unlock()
	a.p.wire.cut.Store(true)
	select {
	case <-in:
	case <-time.After(25 * time.Second):
		t.Fatal("Teams isn't told where we are")
	}
	go func() {
		time.Sleep(300 * time.Millisecond) // while the answer to them is made
		close(hold)
	}()
	a.p.offers(&webrtc.OfferOptions{ICERestart: true})
	a.p.wire.cut.Store(false)
	a.heard("the way they asked for")
	if asked.Load() < 2 {
		t.Error("Teams isn't told again")
	}
}

func TestReached(t *testing.T) {
	for err, want := range map[error]bool{nil: true, statusError{"vídeo", 400}: true, statusError{"vídeo", 403}: true, statusError{"vídeo", 404}: true,
		statusError{"vídeo", 401}: false, statusError{"vídeo", 407}: false, statusError{"vídeo", 408}: false, statusError{"vídeo", 429}: false, statusError{"vídeo", 503}: false, context.DeadlineExceeded: false} {
		if reached(err) != want {
			t.Errorf("%v: %v", err, !want)
		}
	}
}

func TestByTack(t *testing.T) {
	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio); err != nil {
		t.Fatal(err)
	}
	o, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !byTack(o.SDP) {
		t.Errorf("one of ours isn't known:\n%s", o.SDP)
	}
	for _, c := range [][2]string{{"Zk3b", "A7xk2mPq9LrT4vWc8NdYh1Sg"}, {"abcdefghijklmno1", strings.Repeat("a", 32)}, {"", ""}} {
		if byTack("v=0\r\nm=audio 9 RTP/SAVP 111\r\na=rtpmap:111 opus/48000/2\r\na=ice-ufrag:" + c[0] + "\r\na=ice-pwd:" + c[1] + "\r\n") {
			t.Errorf("%q is taken for one of ours", c[0])
		}
	}
}

func TestGone(t *testing.T) {
	for err, want := range map[error]bool{nil: false, statusError{"vídeo", 404}: true, statusError{"vídeo", 500}: false,
		fmt.Errorf("de novo: %w", statusError{"vídeo", 410}): true, context.Canceled: false} {
		if gone(err) != want {
			t.Errorf("%v: %v", err, !want)
		}
	}
}

// lineOf is a line that only runs what it is given.
type lineOf func(ctx context.Context, leg *huddle.Leg) error

func (f lineOf) Run(ctx context.Context, leg *huddle.Leg) error { return f(ctx, leg) }
func (lineOf) SetMuted(bool)                                    {}

// Another way to the group can't be asked for: all is as it was, since the way
// there is may still come back.
func TestGroupKeepsWhatItHas(t *testing.T) {
	b, page, _ := serveRemoteAs(t, true)
	page.mu.Lock()
	page.hook = func(method, u, body string, _ bool) (int, string) {
		if u == personAt+"change" {
			return 503, "{}"
		}
		return 0, ""
	}
	page.mu.Unlock()
	b.rung(strings.Replace(socketAt, "%s", "abc", 1))
	l := b.newLine("GGROUP")
	l.links["mediaRenegotiation"] = personAt + "change"
	was := callShape{{mid: "7"}}
	l.shape, l.theirs, l.direct = was, "theirs", false
	done := make(chan struct{})
	s, err := huddle.Join(context.Background(), huddle.Options{Client: roomCaller{}, SelfID: demo.SelfID, Device: huddle.NewToneDevice(440), Logf: t.Logf,
		Line: func(string) huddle.Line {
			return lineOf(func(ctx context.Context, leg *huddle.Leg) error {
				defer close(done)
				if err := l.reoffer(ctx, leg, nil); err == nil {
					t.Error("nobody took the offer, and there is no error")
				}
				if l.theirs != "theirs" || len(l.shape) != 1 || l.shape[0].mid != "7" || l.reoffered() {
					t.Errorf("it changed: %q, %+v", l.theirs, l.shape)
				}
				if m := leg.Mids(); len(m.Seats) > 0 {
					t.Error("the offer is still there")
				}
				return nil
			})
		}}, "GGROUP")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Leave)
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("it never ran")
	}
}
