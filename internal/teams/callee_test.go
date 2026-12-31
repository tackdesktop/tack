package teams

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net"
	"os"
	"regexp"
	"runtime/pprof"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/huddle"
)

// callee is Teams and one person in it, for a huddle straight to them: a
// connection of their own, which hears and says a tone, and the messages
// Teams passes between the two sides.
type callee struct {
	wire *wire
	t    *testing.T
	b    *Bridge
	pc   *webrtc.PeerConnection

	turn    sync.Mutex
	mu      sync.Mutex
	offer   string            // ours, the last one
	links   map[string]string // where we want to be told
	theirs  string            // their last description
	posts   []string
	cross   bool // the next change of ours meets one of theirs
	deaf    bool // our changes don't reach them
	refuse  int  // the next change of ours is refused, with this code
	more    obj  // addresses that come with their offers
	beside  obj  // and beside them
	moved   bool // Opus is 104 for them, and 111 another codec
	pcm     []int16
	numbers map[string]int // packets heard, by kind and payload number
	answers chan string
}

const (
	personAt       = "https://api.flightproxy.teams.microsoft.com/api/v2/ep/person/"
	ourHz, theirHz = 440, 700
)

// their description as Teams passes it on, and ours as their connection
// takes it: pion never changes its own numbers.
func (p *callee) out(sdp string) string {
	if p.moved {
		sdp = strings.NewReplacer("RTP/SAVP 111", "RTP/SAVP 111 104", "a=rtpmap:111 ", "a=rtpmap:111 SIREN/16000\r\na=rtpmap:104 ", "a=fmtp:111 ", "a=fmtp:104 ", "a=rtcp-fb:111 ", "a=rtcp-fb:104 ").Replace(sdp)
	}
	return sdp
}

func (p *callee) in(sdp string) string {
	return strings.NewReplacer("SAVPF 104", "SAVPF 111", ":104 ", ":111 ").Replace(sdp)
}

func (p *callee) push(name string, body any) {
	raw, _ := json.Marshal(body)
	p.b.callPush(liveEvent{Path: pathOf(p.links[name]), Body: string(raw)})
}

// pathOf is what the socket says of an address of ours, whichever it had then.
func pathOf(u string) string {
	if i := strings.Index(u, callAgent); i >= 0 {
		return u[i:]
	}
	return u
}

// tell is push for what we only gave an address for as the call began.
func (p *callee) tell(name string, body any) {
	raw, _ := json.Marshal(body)
	at := strings.Replace(pathOf(p.links["acceptance"]), "/acceptance", "/"+name, 1)
	p.b.callPush(liveEvent{Path: at, Body: string(raw)})
}

func (p *callee) settle(d webrtc.SessionDescription, err error) string {
	if err != nil {
		p.t.Error(err)
		return ""
	}
	done := webrtc.GatheringCompletePromise(p.pc)
	if err := p.pc.SetLocalDescription(d); err != nil {
		p.t.Error(err)
		return ""
	}
	<-done
	return p.pc.LocalDescription().SDP
}

// takes answers our description.
func (p *callee) takes(ours string) string {
	shape := shapeOf(ours, true)
	plain, err := plainSDP(ours, shape, false)
	if err == nil {
		err = p.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: p.in(plain)})
	}
	if err != nil {
		p.t.Errorf("%v\n%s", err, ours)
		return ""
	}
	sdp, err := teamsSDP(p.settle(p.pc.CreateAnswer(nil)), true, shape, ours, true)
	if err != nil {
		p.t.Error(err)
	}
	p.theirs = sdp
	return p.out(sdp)
}

func (p *callee) hook(method, u, body string, _ bool) (int, string) {
	var o struct {
		Call, Again, Reply struct {
			Links map[string]string
			Media struct{ Blob string } `json:"mediaContent"`
		}
	}
	body = strings.NewReplacer(`"callInvitation"`, `"Call"`, `"mediaNegotiation"`, `"Again"`, `"mediaAnswer":{"call`, `"Reply":{"call`, `"mediaAnswer":{"client`, `"Reply":{"client`).Replace(body)
	_ = json.Unmarshal([]byte(body), &o)
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case u == relayTokens:
		return 200, `{"relay":[{"username":"u","password":"p"}]}`
	case method == "POST" && u == callService:
		p.offer, p.links = o.Call.Media.Blob, o.Call.Links
	case u == personAt+"change":
		p.links["mediaAnswer"], p.links["rejection"] = o.Again.Links["mediaAnswer"], o.Again.Links["rejection"]
		go p.changed(o.Again.Media.Blob)
	case u == personAt+"answer":
		p.answers <- o.Reply.Media.Blob
	case !strings.HasPrefix(u, personAt):
		return 0, ""
	}
	p.posts = append(p.posts, strings.TrimPrefix(u, personAt))
	return 200, `{"links":{"leave":"` + personAt + `leave"}}`
}

// changed is a change of ours reaching them.
func (p *callee) changed(ours string) {
	p.turn.Lock() // one thing after the other, as a client does
	defer p.turn.Unlock()
	p.mu.Lock()
	cross, deaf, refuse := p.cross, p.deaf, p.refuse
	p.cross, p.refuse = false, 0
	p.mu.Unlock()
	if refuse != 0 {
		p.push("rejection", obj{"mediaNegotiationFailure": obj{"code": refuse, "subCode": 1, "phrase": "x"}})
	}
	if deaf || refuse != 0 {
		return
	}
	if !cross {
		p.push("mediaAnswer", obj{"mediaAnswer": obj{"links": obj{}, "mediaContent": obj{"blob": p.takes(ours)}}})
		return
	}
	p.mu.Lock()
	p.moved = true
	p.mu.Unlock()
	p.offers(nil)
}

// offers is a change of theirs, up to our answer.
func (p *callee) offers(how *webrtc.OfferOptions) {
	shape := shapeOf(p.theirs, true)
	sdp, err := teamsSDP(p.settle(p.pc.CreateOffer(how)), true, shape, p.offer, false)
	if err != nil {
		p.t.Error(err)
	}
	links := obj{"mediaAnswer": personAt + "answer"}
	p.mu.Lock()
	maps.Copy(links, p.more)
	beside := p.beside
	p.mu.Unlock()
	raw, _ := json.Marshal(obj{"mediaNegotiation": obj{"links": links, "mediaContent": obj{"blob": p.out(sdp)}}})
	var all obj
	_ = json.Unmarshal(raw, &all)
	if beside != nil {
		all["links"] = beside
	}
	p.tell("mediaRenegotiation", all)
	var answer string
	select {
	case answer = <-p.answers:
	case <-time.After(20 * time.Second):
		p.t.Error("their offer isn't answered")
		return
	}
	plain, err := plainSDP(answer, shape, true)
	if err == nil {
		err = p.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: p.in(plain)})
	}
	if err != nil {
		p.t.Errorf("our answer: %v", err)
	}
}

// numbered is a voice under whatever number it is given.
type numbered struct {
	mu   sync.Mutex
	w    webrtc.TrackLocalWriter
	ssrc webrtc.SSRC
}

func (v *numbered) Bind(c webrtc.TrackLocalContext) (webrtc.RTPCodecParameters, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.w, v.ssrc = c.WriteStream(), c.SSRC()
	return c.CodecParameters()[0], nil
}
func (v *numbered) Unbind(webrtc.TrackLocalContext) error { return nil }
func (v *numbered) ID() string                            { return "mic" }
func (v *numbered) RID() string                           { return "" }
func (v *numbered) StreamID() string                      { return "ana" }
func (v *numbered) Kind() webrtc.RTPCodecType             { return webrtc.RTPCodecTypeAudio }
func (v *numbered) send(h rtp.Header, pkt []byte) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if h.SSRC = uint32(v.ssrc); v.w != nil {
		_, _ = v.w.WriteRTP(&h, pkt)
	}
}

func newCallee(t *testing.T, b *Bridge) *callee {
	se, wire := webrtc.SettingEngine{}, &wire{}
	if udp := lan(t); udp != nil {
		wire.PacketConn = udp
		se.SetICEUDPMux(webrtc.NewICEUDPMux(nil, wire))
	}
	pc, err := webrtc.NewAPI(webrtc.WithSettingEngine(se)).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	p := &callee{t: t, b: b, pc: pc, wire: wire, numbers: map[string]int{}, answers: make(chan string, 4)}
	voice := &numbered{}
	if _, err = pc.AddTrack(voice); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop); _ = pc.Close() })
	pc.OnTrack(func(tr *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		dec, _ := huddle.NewOpusDecoder(1)
		defer dec.Close()
		for buf := make([]byte, 1600); ; {
			n, _, err := tr.Read(buf)
			if err != nil && !errors.Is(err, webrtc.ErrCodecNotFound) {
				return
			}
			pkt := &rtp.Packet{}
			if pkt.Unmarshal(buf[:n]) != nil {
				continue
			}
			p.mu.Lock()
			p.numbers[fmt.Sprint(tr.Kind(), pkt.PayloadType)]++
			if tr.Kind() == webrtc.RTPCodecTypeAudio {
				if pcm, err := dec.Decode(pkt.Payload); err == nil {
					p.pcm = append(p.pcm, pcm...)
				}
			}
			p.mu.Unlock()
		}
	})
	go func() {
		enc, _ := huddle.NewOpusEncoder(1, 32000, true)
		defer enc.Close()
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for n, seq := 0, uint16(0); ; seq++ {
			select {
			case <-stop:
				return
			case <-tick.C:
			}
			pcm := make([]int16, 960)
			for i := range pcm {
				pcm[i] = int16(6000 * math.Sin(2*math.Pi*theirHz*float64(n)/48000))
				n++
			}
			if pkt, err := enc.Encode(pcm, 960, make([]byte, 0, 1500)); err == nil {
				p.mu.Lock()
				number := uint8(111)
				if p.moved {
					number = 104
				}
				p.mu.Unlock()
				voice.send(rtp.Header{Version: 2, PayloadType: number, SequenceNumber: seq, Timestamp: uint32(n)}, pkt)
			}
		}
	}()
	return p
}

// ear is a sound card: a tone at the microphone, and what the speakers play.
type ear struct {
	stop chan struct{}
	once sync.Once
	mu   sync.Mutex
	pcm  []int16
}

func (e *ear) Start(capture, playback func([]int16)) error {
	go func() {
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		in, out := make([]int16, 480), make([]int16, 960)
		for n := 0; ; {
			select {
			case <-e.stop:
				return
			case <-tick.C:
			}
			for i := range in {
				in[i] = int16(6000 * math.Sin(2*math.Pi*ourHz*float64(n)/48000))
				n++
			}
			capture(in)
			playback(out)
			e.mu.Lock()
			for i := 0; i < len(out); i += 2 {
				e.pcm = append(e.pcm, out[i])
			}
			e.mu.Unlock()
		}
	}()
	return nil
}
func (e *ear) Close() { e.once.Do(func() { close(e.stop) }) }

func take(mu *sync.Mutex, pcm *[]int16) []int16 {
	mu.Lock()
	defer mu.Unlock()
	p := *pcm
	*pcm = nil
	return p
}

// toneIn is how much of pcm is at hz and how much is not, in dBFS.
func toneIn(pcm []int16, hz float64) (at, rest float64) {
	const win = 4800
	var in, all float64
	n := 0.0
	for ; len(pcm) >= win; pcm = pcm[win:] {
		var c, s float64
		for i, v := range pcm[:win] {
			f, a := float64(v)/32768, 2*math.Pi*hz*float64(i)/48000
			c, s, all = c+f*math.Cos(a), s+f*math.Sin(a), all+f*f/win
		}
		in += 2 * (c*c + s*s) / (win * win)
		n++
	}
	db := func(v float64) float64 { return 10 * math.Log10(max(v/max(n, 1), 1e-10)) }
	return db(in), db(all - in)
}

// steady is toneIn of a sound that goes on all the time: the middle of its
// tenths of a second. One where a busy machine skipped a beat says nothing
// about the sound, and a sound that is bad is bad in most of them.
func steady(pcm []int16, hz float64) (at, rest float64) {
	var ats, rests []float64
	for ; len(pcm) >= 4800; pcm = pcm[4800:] {
		a, r := toneIn(pcm[:4800], hz)
		ats, rests = append(ats, a), append(rests, r)
	}
	if len(ats) == 0 {
		return -100, -100
	}
	slices.Sort(ats)
	slices.Sort(rests)
	return ats[len(ats)/2], rests[len(rests)/2]
}

// A huddle with one person, from the click to the end, as Teams runs it: it
// rings, their client answers twice before they pick up, both sides hear each
// other, and then the camera goes on just as they change something and give
// Opus another number.
func TestHuddleWithSomeone(t *testing.T) {
	b, page, call := serveRemoteAs(t, true)
	p := newCallee(t, b)
	page.mu.Lock()
	page.hook = p.hook
	page.mu.Unlock()
	b.rung(`{"channel":"endpoint","endpointId":"e1","trouterUri":"https://x.trouter.teams.microsoft.com:3443/v4/f/abc//unifiedPresenceService"}`)
	dm, card := b.byConv[chatID], &ear{stop: make(chan struct{})}
	ended := make(chan error, 1)
	line := func() (h shownHuddle) { // what the conversation says of it
		t.Helper()
		hs, _ := huddlesIn(t, call, dm)
		if len(hs) != 1 {
			t.Fatalf("%d lines in the conversation", len(hs))
		}
		return hs[0]
	}
	s, err := huddle.Join(context.Background(), huddle.Options{Client: roomCaller{}, SelfID: demo.SelfID, Device: card, AGC: true,
		Line:       func(string) huddle.Line { return b.newLine(dm) },
		OpenCamera: func(func(string, ...any)) (huddle.Camera, error) { return huddle.NewTestCamera(160, 90, 15), nil },
		OnEnd:      func(err error) { ended <- err }, Logf: t.Logf}, dm)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Leave)
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(15 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				p.mu.Lock()
				defer p.mu.Unlock()
				t.Fatalf("%s: %+v, %v", what, s.State().Camera, p.posts)
			}
		}
	}
	both := func(when string) {
		t.Helper()
		var ours, theirs []int16
		for range 6 { // a machine too busy to keep a sound card's time gets another go
			time.Sleep(400 * time.Millisecond)
			take(&card.mu, &card.pcm)
			take(&p.mu, &p.pcm)
			time.Sleep(1200 * time.Millisecond)
			if ours, theirs = take(&card.mu, &card.pcm), take(&p.mu, &p.pcm); len(ours) > 52800 && len(ours) < 62400 {
				break
			}
		}
		if at, rest := steady(ours, theirHz); at < -30 || rest > at-15 {
			t.Errorf("%s: we hear %.0f dB of them and %.0f of noise", when, at, rest)
		}
		if at, rest := steady(theirs, ourHz); at < -30 || rest > at-15 {
			t.Errorf("%s: they hear %.0f dB of us and %.0f of noise", when, at, rest)
		}
	}

	until("nobody was called", func() bool { p.mu.Lock(); defer p.mu.Unlock(); return p.offer != "" })
	until("it doesn't ring", func() bool { return s.State().Ringing })
	until("no line", func() bool { hs, _ := huddlesIn(t, call, dm); return len(hs) == 1 })
	if h := line(); h.Room.Ended || !slices.Equal(h.Room.Now, []string{demo.SelfID}) {
		t.Errorf("while it rings: %+v", h)
	}
	sdp := p.takes(p.offer)
	for range 2 {
		p.push("mediaAnswer", obj{"mediaAnswer": obj{"links": obj{"mediaAcknowledgement": personAt + "ack"}, "mediaContent": obj{"blob": sdp}}})
	}
	time.Sleep(200 * time.Millisecond)
	p.push("acceptance", obj{"callAcceptance": obj{"links": obj{"mediaRenegotiation": personAt + "change", "callLeg": personAt + "leg"},
		"acceptedBy": obj{"id": "8:orgid:ana"}, "mediaContent": obj{"blob": sdp, "fromMixer": false}}})
	until("not connected", func() bool { return s.State().Phase == huddle.Connected })
	both("once they answered")
	if h := line(); h.Room.Ended || !slices.Equal(h.Room.Now, []string{demo.SelfID, b.userID("8:orgid:ana")}) || s.State().Ringing {
		t.Errorf("once they answered: %+v", h)
	}

	p.mu.Lock()
	p.cross = true
	p.mu.Unlock()
	s.SetCamera(true)
	until("the camera didn't go on", func() bool { return s.State().Camera.State == huddle.CameraOn })
	p.mu.Lock()
	clear(p.numbers)
	p.mu.Unlock()
	both("with the camera, and Opus renumbered")
	until("they get no picture", func() bool { p.mu.Lock(); defer p.mu.Unlock(); return len(p.numbers) >= 2 }) // a slow Mac takes seconds to make an encoder
	p.mu.Lock()
	if p.numbers["audio 111"] != 0 || p.numbers["audio 104"] == 0 || len(p.numbers) < 2 {
		t.Errorf("they got %v", p.numbers)
	}
	p.mu.Unlock()

	p.push("end", obj{"callEnd": obj{"code": 0, "phrase": "bye"}})
	select {
	case err := <-ended:
		if err != nil {
			t.Errorf("it ended with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("they left and it goes on")
		_ = pprof.Lookup("goroutine").WriteTo(os.Stderr, 1) // what it waits for
	}
	until("the line says it goes on", func() bool { return line().Room.Ended })
	if h := line(); len(h.Room.Who) != 2 {
		t.Errorf("over: %+v", h)
	}
}

// Nobody answers: it ends by itself, with the reason that has no dialog, and
// the line in the conversation has only who called.
func TestHuddleNobodyAnswers(t *testing.T) {
	b, page, call := serveRemoteAs(t, true)
	p := newCallee(t, b)
	page.mu.Lock()
	page.hook = p.hook
	page.mu.Unlock()
	b.rung(`{"channel":"endpoint","endpointId":"e1","trouterUri":"https://x.trouter.teams.microsoft.com:3443/v4/f/abc//unifiedPresenceService"}`)
	dm, ended := b.byConv[chatID], make(chan error, 1)
	s, err := huddle.Join(context.Background(), huddle.Options{Client: roomCaller{}, SelfID: demo.SelfID, Device: &ear{stop: make(chan struct{})},
		Line:  func(string) huddle.Line { return b.newLine(dm) },
		OnEnd: func(err error) { ended <- err }, Logf: t.Logf}, dm)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Leave)
	eventually(t, "it doesn't ring", func() bool { return s.State().Ringing })
	p.push("end", obj{"callEnd": obj{"code": 480, "subCode": 10114, "phrase": "no answer"}})
	select {
	case err := <-ended:
		if !errors.Is(err, huddle.ErrNoAnswer) {
			t.Errorf("it ended with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("it goes on")
	}
	eventually(t, "the line says it goes on", func() bool {
		hs, _ := huddlesIn(t, call, dm)
		return len(hs) == 1 && hs[0].Room.Ended && slices.Equal(hs[0].Room.Who, []string{demo.SelfID})
	})
}

// Teams says nothing after it rang: the socket is asked to show that it is
// there. When it comes back somewhere else, this call can't hear the other side
// any more, and ends instead of leaving them in one that never starts.
func TestHuddleNobodyIsHeard(t *testing.T) {
	const at = `{"channel":"endpoint","endpointId":"e1","trouterUri":"https://x.trouter.teams.microsoft.com:3443/v4/f/%s//unifiedPresenceService"}`
	was := deafAfter
	deafAfter = 300 * time.Millisecond
	defer func() { deafAfter = was }()
	b, page, _ := serveRemoteAs(t, true)
	p := newCallee(t, b)
	page.mu.Lock()
	page.hook = p.hook
	page.mu.Unlock()
	b.rung(fmt.Sprintf(at, "abc"))
	dm, ended := b.byConv[chatID], make(chan error, 1)
	s, err := huddle.Join(context.Background(), huddle.Options{Client: roomCaller{}, SelfID: demo.SelfID, Device: &ear{stop: make(chan struct{})},
		Line:  func(string) huddle.Line { return b.newLine(dm) },
		OnEnd: func(err error) { ended <- err }, Logf: t.Logf}, dm)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Leave)
	eventually(t, "the socket isn't asked", func() bool { b.live.mu.Lock(); defer b.live.mu.Unlock(); return b.live.woke })
	b.rung(fmt.Sprintf(at, "def"))
	select {
	case err := <-ended:
		var told *huddle.CallError
		if !errors.As(err, &told) {
			t.Errorf("it ended with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("it goes on ringing")
	}
}

// The first addresses don't open a way through, as between two offices: we
// say ours again after a few seconds, and don't leave both waiting in silence
// for the quarter of a minute Teams takes to.
func TestHuddleSaysItsAddressesAgain(t *testing.T) {
	was := slowAfter
	slowAfter = 400 * time.Millisecond
	defer func() { slowAfter = was }()
	b, page, _ := serveRemoteAs(t, true)
	p := newCallee(t, b)
	page.mu.Lock()
	page.hook = p.hook
	page.mu.Unlock()
	b.rung(`{"channel":"endpoint","endpointId":"e1","trouterUri":"https://x.trouter.teams.microsoft.com:3443/v4/f/abc//unifiedPresenceService"}`)
	dm := b.byConv[chatID]
	s, err := huddle.Join(context.Background(), huddle.Options{Client: roomCaller{}, SelfID: demo.SelfID, Device: &ear{stop: make(chan struct{})},
		Line: func(string) huddle.Line { return b.newLine(dm) }, Logf: t.Logf}, dm)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Leave)
	eventually(t, "nobody was called", func() bool { p.mu.Lock(); defer p.mu.Unlock(); return p.offer != "" })
	lost := func(sdp string) string { // on the way
		return regexp.MustCompile(`(?m)^a=(x-)?candidate.*\r?\n`).ReplaceAllString(sdp, "")
	}
	sdp := lost(p.takes(lost(p.offer)))
	if n := addresses(sdp); n != "nenhum" {
		t.Fatalf("they still say %s", n)
	}
	p.push("acceptance", obj{"callAcceptance": obj{"links": obj{"mediaRenegotiation": personAt + "change", "callLeg": personAt + "leg"},
		"acceptedBy": obj{"id": "8:orgid:ana"}, "mediaContent": obj{"blob": sdp, "fromMixer": false}}})
	eventually(t, "they never hear us", func() bool { return len(take(&p.mu, &p.pcm)) > 0 })
}

func TestAddresses(t *testing.T) {
	sdp := "v=0\r\nm=audio 9 RTP/SAVP 111\r\na=candidate:1 1 UDP 1 192.0.2.1 1 typ host\r\na=candidate:2 1 udp 1 192.0.2.2 1 typ srflx raddr 0.0.0.0 rport 0\r\n" +
		"a=candidate:3 1 tcp 1 192.0.2.3 1 typ srflx\r\na=candidate:3 2 udp 1 192.0.2.3 1 typ relay\r\na=x-candidate-ipv6:4 1 UDP 1 2001:db8::1 1 typ host\r\nm=video 9 RTP/SAVP 106\r\na=candidate:5 1 udp 1 192.0.2.5 1 typ relay\r\n"
	if got := addresses(sdp); got != "1 host, 1 host v6, 1 srflx, 1 srflx tcp" {
		t.Error(got)
	}
	if got := addresses("v=0\r\n"); got != "nenhum" {
		t.Error(got)
	}
}

// wire is their network, which can be cut.
type wire struct {
	net.PacketConn
	cut atomic.Bool
}

func (w *wire) ReadFrom(b []byte) (int, net.Addr, error) {
	for {
		n, a, err := w.PacketConn.ReadFrom(b)
		if err != nil || !w.cut.Load() {
			return n, a, err
		}
	}
}

func (w *wire) WriteTo(b []byte, a net.Addr) (int, error) {
	if w.cut.Load() {
		return len(b), nil
	}
	return w.PacketConn.WriteTo(b, a)
}

// lan is a socket at this computer's address in its network, nil without one.
func lan(t *testing.T) net.PacketConn {
	as, _ := net.InterfaceAddrs()
	for _, a := range as {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsGlobalUnicast() {
			if udp, err := net.ListenPacket("udp4", net.JoinHostPort(n.IP.String(), "0")); err == nil {
				t.Cleanup(func() { _ = udp.Close() })
				return udp
			}
		}
	}
	return nil
}
