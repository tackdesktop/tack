package huddle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

// A call straight to one person, sound and all: the session's own sound card,
// codec and connection on one side, and on the other somebody else's client,
// which gets ready when it wants, sends what isn't speech too, and offers
// again whenever it likes.

type lineRooms struct{}

func (lineRooms) Call(_ context.Context, method string, _ url.Values, out any) error {
	return json.Unmarshal([]byte(`{"ok":true,"call":{"call_id":"R1","free_willy":{"meeting":{"MeetingId":"R1","MediaPlacement":{"AudioHostUrl":"line:D1","SignalingUrl":"line:D1"}},"attendee":{"AttendeeId":"a1","JoinToken":"x"}}},"huddle":{"id":"R1"}}`), out)
}

// voiceCard is a sound card whose microphone hears a tone and which keeps what
// it plays.
type voiceCard struct {
	hz     float64
	stop   chan struct{}
	once   sync.Once
	mu     sync.Mutex
	played []int16 // the left channel
}

func (c *voiceCard) Start(capture, playback func([]int16)) error {
	go func() {
		t := time.NewTicker(10 * time.Millisecond)
		defer t.Stop()
		in, out := make([]int16, sampleRate/100), make([]int16, sampleRate/100*playChannels)
		for n := 0; ; {
			select {
			case <-c.stop:
				return
			case <-t.C:
			}
			for i := range in {
				in[i] = int16(6000 * math.Sin(2*math.Pi*c.hz*float64(n)/sampleRate))
				n++
			}
			capture(in)
			playback(out)
			c.mu.Lock()
			for i := 0; i < len(out); i += playChannels {
				c.played = append(c.played, out[i])
			}
			c.mu.Unlock()
		}
	}()
	return nil
}

func (c *voiceCard) Close() { c.once.Do(func() { close(c.stop) }) }

func (c *voiceCard) heard() []int16 {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.played
	c.played = nil
	return p
}

// tone splits pcm's energy into what is at hz and all else, in dBFS.
func tone(pcm []int16, hz float64) (at, rest float64) {
	const win = sampleRate / 10
	var in, all float64
	n := 0
	for ; len(pcm) >= win; pcm = pcm[win:] {
		var c, s, e float64
		for i, v := range pcm[:win] {
			f := float64(v) / 32768
			p := 2 * math.Pi * hz * float64(i) / sampleRate
			c, s, e = c+f*math.Cos(p), s+f*math.Sin(p), e+f*f
		}
		in += 2 * (c*c + s*s) / (win * win)
		all += e / win
		n++
	}
	if n == 0 {
		return -100, -100
	}
	db := func(v float64) float64 { return 10 * math.Log10(max(v/float64(n), 1e-10)) }
	return db(in), db(all - in)
}

// steady is tone of a sound that goes on all the time: the middle of its
// tenths of a second. One where a busy machine skipped a beat says nothing
// about the sound, and a sound that is bad is bad in most of them.
func steady(pcm []int16, hz float64) (at, rest float64) {
	var ats, rests []float64
	for ; len(pcm) >= 4800; pcm = pcm[4800:] {
		a, r := tone(pcm[:4800], hz)
		ats, rests = append(ats, a), append(rests, r)
	}
	if len(ats) == 0 {
		return -100, -100
	}
	slices.Sort(ats)
	slices.Sort(rests)
	return ats[len(ats)/2], rests[len(rests)/2]
}

// rawTrack sends packets as they are given.
type rawTrack struct {
	id   string
	kind webrtc.RTPCodecType
	mime string
	mu   sync.Mutex
	w    webrtc.TrackLocalWriter
	ssrc uint32
	seq  uint16
	ts   uint32
	last []said
}

func (r *rawTrack) Bind(c webrtc.TrackLocalContext) (webrtc.RTPCodecParameters, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.w, r.ssrc = c.WriteStream(), uint32(c.SSRC())
	for _, p := range c.CodecParameters() {
		if strings.EqualFold(p.MimeType, r.mime) {
			return p, nil
		}
	}
	return webrtc.RTPCodecParameters{}, webrtc.ErrUnsupportedCodec
}
func (r *rawTrack) Unbind(webrtc.TrackLocalContext) error { return nil }
func (r *rawTrack) ID() string                            { return r.id }
func (r *rawTrack) RID() string                           { return "" }
func (r *rawTrack) StreamID() string                      { return "them" }
func (r *rawTrack) Kind() webrtc.RTPCodecType             { return r.kind }

func (r *rawTrack) send(pt uint8, payload []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.w == nil {
		return
	}
	r.seq++
	r.ts += frameSamples
	_, _ = r.w.WriteRTP(&rtp.Header{Version: 2, PayloadType: pt, SequenceNumber: r.seq, Timestamp: r.ts, SSRC: r.ssrc}, payload)
}

// sendTwice sends pkt behind the one before it, and loses every seventh.
func (r *rawTrack) sendTwice(pkt []byte) {
	r.mu.Lock()
	body := withEarlier(ptOpus, r.last, r.ts+frameSamples, pkt)
	r.last = []said{{r.ts + frameSamples, slices.Clone(pkt)}}
	lose := (r.seq+1)%7 == 0
	if lose {
		r.seq++
		r.ts += frameSamples
	}
	r.mu.Unlock()
	if !lose {
		r.send(redNumber, body)
	}
}

// lateConn is a network that loses everything until open.
type lateConn struct {
	net.PacketConn
	open atomic.Bool
}

func (c *lateConn) ReadFrom(b []byte) (int, net.Addr, error) {
	for {
		n, a, err := c.PacketConn.ReadFrom(b)
		if err != nil || c.open.Load() {
			return n, a, err
		}
	}
}

func (c *lateConn) WriteTo(b []byte, a net.Addr) (int, error) {
	if !c.open.Load() {
		return len(b), nil
	}
	return c.PacketConn.WriteTo(b, a)
}

const (
	ptOpus, ptMoved = 111, 102 // Opus, and Opus once they renumbered it
	ptNoise         = 13       // Teams' comfort noise
	theirHz, ourHz  = 700, 440
)

// them is the other person's client.
type them struct {
	t     *testing.T
	pc    *webrtc.PeerConnection
	net   *lateConn
	mic   *rawTrack
	mu    sync.Mutex
	pcm   []int16
	pts   map[string]int // packets by kind of line and codec
	seq   uint16
	lost  int         // of the sound's packets
	moved atomic.Bool // their Opus is ptMoved, and ptOpus something else
	twice atomic.Bool // they send each packet twice, and lose every seventh of all
	ssrc  uint32      // of our sound
	stop  chan struct{}
}

func newThem(t *testing.T) *them {
	t.Helper()
	me := &webrtc.MediaEngine{}
	reg := func(mime string, pt webrtc.PayloadType, clock uint32, ch uint16, fmtp string, k webrtc.RTPCodecType) {
		if err := me.RegisterCodec(webrtc.RTPCodecParameters{RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: mime, ClockRate: clock, Channels: ch, SDPFmtpLine: fmtp}, PayloadType: pt}, k); err != nil {
			t.Fatal(err)
		}
	}
	reg(webrtc.MimeTypeOpus, ptOpus, 48000, 2, "minptime=10;useinbandfec=1", webrtc.RTPCodecTypeAudio)
	reg(mimeRed, redNumber, 48000, 2, "111/111", webrtc.RTPCodecTypeAudio)
	reg(webrtc.MimeTypeH264, 106, 90000, 0, lineH264, webrtc.RTPCodecTypeVideo)
	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &them{t: t, net: &lateConn{PacketConn: udp}, pts: map[string]int{}, stop: make(chan struct{})}
	p.net.open.Store(true)
	se := webrtc.SettingEngine{}
	se.SetIncludeLoopbackCandidate(true)
	se.SetICEUDPMux(webrtc.NewICEUDPMux(nil, p.net))
	if p.pc, err = webrtc.NewAPI(webrtc.WithMediaEngine(me), webrtc.WithSettingEngine(se)).NewPeerConnection(webrtc.Configuration{}); err != nil {
		t.Fatal(err)
	}
	p.mic = &rawTrack{id: "mic", kind: webrtc.RTPCodecTypeAudio, mime: webrtc.MimeTypeOpus}
	if _, err := p.pc.AddTrack(p.mic); err != nil {
		t.Fatal(err)
	}
	p.pc.OnTrack(func(tr *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		dec, err := NewOpusDecoder(1)
		if err != nil {
			t.Error(err)
			return
		}
		defer dec.Close()
		played := uint16(0)
		for buf := make([]byte, 1500); ; {
			n, _, err := tr.Read(buf)
			if err != nil && !errors.Is(err, webrtc.ErrCodecNotFound) { // a number it doesn't know is read all the same
				return
			}
			pkt := &rtp.Packet{}
			if err := pkt.Unmarshal(buf[:n]); err != nil {
				t.Error(err)
				continue
			}
			if p.twice.Load() && tr.Kind() == webrtc.RTPCodecTypeAudio && pkt.SequenceNumber%7 == 0 {
				continue
			}
			all := []*rtp.Packet{pkt}
			if pkt.PayloadType == redNumber {
				all = slices.DeleteFunc(apart(pkt, func(n uint8) bool { return n == ptOpus }), func(one *rtp.Packet) bool { return int16(one.SequenceNumber-played) <= 0 })
			}
			played = pkt.SequenceNumber
			p.mu.Lock()
			if tr.Kind() == webrtc.RTPCodecTypeAudio {
				p.ssrc = pkt.SSRC
			}
			p.pts[tr.Kind().String()+"/"+tr.Codec().MimeType]++
			p.pts[fmt.Sprint(tr.Kind(), " ", pkt.PayloadType)]++
			if tr.Kind() == webrtc.RTPCodecTypeAudio {
				if d := pkt.SequenceNumber - p.seq; p.seq != 0 && d != 1 {
					p.lost += int(int16(d)) - 1
				}
				p.seq = pkt.SequenceNumber
			}
			p.mu.Unlock()
			if tr.Kind() == webrtc.RTPCodecTypeAudio {
				for _, one := range all {
					if pcm, err := dec.Decode(one.Payload); err == nil {
						p.mu.Lock()
						p.pcm = append(p.pcm, pcm...)
						p.mu.Unlock()
					}
				}
			}
		}
	})
	t.Cleanup(func() { close(p.stop); _ = p.pc.Close(); _ = udp.Close() })
	return p
}

// speak sends a tone, and every so often a packet that isn't speech.
func (p *them) speak(noise bool) {
	enc, err := NewOpusEncoder(1, 32000, true)
	if err != nil {
		p.t.Error(err)
		return
	}
	defer enc.Close()
	t := time.NewTicker(20 * time.Millisecond)
	defer t.Stop()
	pcm, buf := make([]int16, frameSamples), make([]byte, 0, 1500)
	for n := 0; ; {
		select {
		case <-p.stop:
			return
		case <-t.C:
		}
		for i := range pcm {
			pcm[i] = int16(6000 * math.Sin(2*math.Pi*theirHz*float64(n)/sampleRate))
			n++
		}
		if noise && n/frameSamples%25 == 10 {
			p.mic.send(ptNoise, []byte{40})
			continue
		}
		if pkt, err := enc.Encode(pcm, frameSamples, buf); err == nil {
			if p.twice.Load() {
				p.mic.sendTwice(pkt)
			} else if p.moved.Load() {
				if n/frameSamples%5 == 0 {
					p.mic.send(ptOpus, []byte{0x78, 0xff, 0x13, 0x55, 0xaa, 0x91, 0x07, 0xc3, 0x3e, 0x68})
				}
				p.mic.send(ptMoved, pkt)
			} else {
				p.mic.send(ptOpus, pkt)
			}
		}
	}
}

func (p *them) heard() []int16 {
	p.mu.Lock()
	defer p.mu.Unlock()
	h := p.pcm
	p.pcm = nil
	return h
}

func (p *them) answer(offer string) string {
	p.t.Helper()
	if err := p.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}); err != nil {
		p.t.Fatal(err)
	}
	a, err := p.pc.CreateAnswer(nil)
	if err != nil {
		p.t.Fatal(err)
	}
	return p.settle(a)
}

func (p *them) offer() string {
	p.t.Helper()
	o, err := p.pc.CreateOffer(nil)
	if err != nil {
		p.t.Fatal(err)
	}
	return p.settle(o)
}

func (p *them) settle(d webrtc.SessionDescription) string {
	p.t.Helper()
	g := webrtc.GatheringCompletePromise(p.pc)
	if err := p.pc.SetLocalDescription(d); err != nil {
		p.t.Fatal(err)
	}
	<-g
	return p.pc.LocalDescription().SDP
}

// scripted is a Line that does what the test says, on Run's goroutine.
type scripted struct {
	leg  *Leg
	do   chan func()
	up   chan struct{}
	turn func(offer string) (answer string, err error) // Renegotiate's other side
}

func (l *scripted) Run(ctx context.Context, leg *Leg) error {
	l.leg = leg
	close(l.up)
	for {
		select {
		case <-ctx.Done():
			return nil
		case f := <-l.do:
			f()
		}
	}
}
func (l *scripted) SetMuted(bool) {}
func (l *scripted) Renegotiate() (err error) {
	l.on(func() {
		var o, a string
		if o, err = l.leg.Reoffer(context.Background()); err != nil {
			return
		}
		if !strings.Contains(o, "a=candidate:") {
			err = errors.New("the new offer has no addresses")
			return
		}
		if a, err = l.turn(o); err != nil {
			l.leg.Withdraw()
			return
		}
		err = l.leg.Reanswered(a)
	})
	return err
}

func (l *scripted) on(f func()) {
	done := make(chan struct{})
	l.do <- func() { defer close(done); f() }
	<-done
}

// lineCall is a session and the other person's client, not connected yet.
func lineCall(t *testing.T) (*Session, *scripted, *voiceCard, *them) {
	t.Helper()
	l, card := &scripted{do: make(chan func()), up: make(chan struct{})}, &voiceCard{hz: ourHz, stop: make(chan struct{})}
	s, err := Join(context.Background(), Options{Client: lineRooms{}, SelfID: "U1", Device: card, AGC: true, Logf: t.Logf,
		OpenCamera: func(func(string, ...any)) (Camera, error) { return NewTestCamera(320, 240, 15), nil },
		Line:       func(string) Line { return l }}, "D1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Leave() })
	<-l.up
	return s, l, card, newThem(t)
}

// While it rings the caller waits, and no longer once they are there.
func TestLineRings(t *testing.T) {
	s, l, _, p := lineCall(t)
	l.on(l.leg.Ringing)
	if st := s.State(); !st.Ringing || st.Phase != Connecting {
		t.Errorf("ringing: %v %v", st.Ringing, st.Phase)
	}
	s.PlayLocal(make([]int16, sampleRate), true) // what the interface plays meanwhile
	go p.speak(false)
	l.dial(t, p)
	if s.LocalPlaying() {
		t.Error("the music goes on over their voice")
	}
	l.on(l.leg.Ringing) // late: they are here already
	if s.State().Ringing {
		t.Error("still ringing")
	}
}

// dial has the session call them.
func (l *scripted) dial(t *testing.T, p *them) {
	t.Helper()
	l.on(func() {
		o, err := l.leg.Offer(context.Background(), nil, true, 0)
		if err == nil {
			err = l.leg.Answer(p.answer(o))
		}
		if err != nil {
			t.Error(err)
		}
		l.leg.Connected()
	})
}

// both checks a second of sound each way. A machine too busy to keep a sound
// card's time is given another go.
func both(t *testing.T, when string, card *voiceCard, p *them) {
	t.Helper()
	var ours, theirs []int16
	for range 6 {
		time.Sleep(400 * time.Millisecond)
		card.heard()
		p.heard()
		time.Sleep(1200 * time.Millisecond)
		if ours, theirs = card.heard(), p.heard(); len(ours) > sampleRate*11/10 && len(ours) < sampleRate*13/10 {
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

// Whoever picks up may take a while to be reachable: their client is still
// opening the microphone. The connection has to be there when they are.
func TestLinePeerReadyLate(t *testing.T) {
	_, l, card, p := lineCall(t)
	p.net.open.Store(false)
	go p.speak(false)
	l.dial(t, p)
	time.Sleep(4 * time.Second)
	p.net.open.Store(true)
	open := time.Now()
	for l.state() != "connected" {
		if time.Since(open) > 3*time.Second {
			t.Fatalf("still %s 3 s after they were ready", l.state())
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Logf("connected %v after they were ready", time.Since(open).Round(10*time.Millisecond))
	both(t, "after", card, p)
}

func (l *scripted) state() (s string) {
	l.on(func() { s = l.leg.State() })
	return s
}

// Comfort noise and the like come between the words, in numbers nobody
// described: they aren't speech, and don't end it.
func TestLineHearsPastOtherPackets(t *testing.T) {
	_, l, card, p := lineCall(t)
	go p.speak(true)
	l.dial(t, p)
	time.Sleep(1500 * time.Millisecond)
	both(t, "with comfort noise", card, p)
}

// Both sides change something at once: the camera here, and an offer of theirs
// that crosses ours, which they refuse. The sound goes on, and the next offer
// of either side works.
func TestLineOffersCross(t *testing.T) {
	s, l, card, p := lineCall(t)
	go p.speak(false)
	l.dial(t, p)
	time.Sleep(time.Second)
	both(t, "at first", card, p)

	accept := func() {
		o := p.offer()
		a, err := l.leg.Accept(context.Background(), nil, o, l.leg.Mids(), true)
		if err == nil {
			err = p.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: a})
		}
		if err != nil {
			t.Errorf("their offer: %v", err)
		}
	}
	crossed := make(chan bool, 9)
	first := true
	l.turn = func(offer string) (string, error) {
		if first {
			first = false
			l.leg.Withdraw()
			accept()
			crossed <- true
			return "", ErrCrossed
		}
		return p.answer(offer), nil
	}
	s.SetCamera(true)
	select {
	case <-crossed:
	case <-time.After(5 * time.Second):
		t.Fatal("the camera asked for nothing")
	}
	both(t, "after the offers crossed", card, p)
	l.on(accept)
	both(t, "after another offer of theirs", card, p)
	if st := s.CameraStatus(); st.State != CameraOn {
		t.Errorf("the camera didn't try again: %v %s", st.State, st.Err)
	}
	both(t, "with the camera on", card, p)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pts["video/"+webrtc.MimeTypeH264] == 0 {
		t.Errorf("no picture came: %v", p.pts)
	}
}

// They look for another way to us, as after a change of network: their offer
// has other credentials and the same key. It is the same connection, which goes
// on; a new one has another key, and their side can't take that.
func TestLineTheyRestart(t *testing.T) {
	_, l, card, p := lineCall(t)
	go p.speak(false)
	l.dial(t, p)
	time.Sleep(time.Second)
	both(t, "at first", card, p)
	l.on(func() {
		was := l.leg.cur
		o, err := p.pc.CreateOffer(&webrtc.OfferOptions{ICERestart: true})
		if err != nil {
			t.Error(err)
			return
		}
		a, err := l.leg.Accept(context.Background(), nil, p.settle(o), l.leg.Mids(), true)
		if err == nil {
			err = p.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: a})
		}
		if err != nil {
			t.Error(err)
		}
		if l.leg.cur != was {
			t.Error("it is another connection")
		}
	})
	time.Sleep(time.Second)
	both(t, "after they went another way", card, p)
}

// They offer again with another number for Opus, and the old one is some
// other codec's now. Sent under the old number our voice is static in their
// ear, and what they send under it is static in ours.
func TestLineOpusRenumbered(t *testing.T) {
	_, l, card, p := lineCall(t)
	go p.speak(false)
	l.dial(t, p)
	time.Sleep(time.Second)
	both(t, "at first", card, p)
	// pion keeps its own numbers: the test changes them on the way
	there := strings.NewReplacer("SAVPF 111", "SAVPF 111 102", "a=rtpmap:111 opus/48000/2", "a=rtpmap:111 SIREN/16000\r\na=rtpmap:102 opus/48000/2", "a=fmtp:111 ", "a=fmtp:102 ")
	back := strings.NewReplacer("SAVPF 102", "SAVPF 111", ":102 ", ":111 ")
	var answer string
	l.on(func() {
		o := there.Replace(p.offer())
		if opusNumber(o) != ptMoved {
			t.Errorf("the test's offer has Opus as %d", opusNumber(o))
		}
		a, err := l.leg.Accept(context.Background(), nil, o, l.leg.Mids(), true)
		if err == nil {
			err = p.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: back.Replace(a)})
		}
		if err != nil {
			t.Error(err)
		}
		answer = a
	})
	if n := opusNumber(answer); n != ptMoved || strings.Contains(answer, "rtpmap:111 ") || !strings.Contains(answer, "a=fmtp:97 102/102\r\n") {
		t.Errorf("we answered with Opus as %d:\n%s", n, answer)
	}
	p.moved.Store(true)
	time.Sleep(100 * time.Millisecond)
	p.mu.Lock()
	clear(p.pts)
	p.mu.Unlock()
	both(t, "renumbered", card, p)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pts["audio 111"] != 0 || p.pts["audio 102"] == 0 {
		t.Errorf("we sent %v", p.pts)
	}
}

// They say that they lose some of our voice: it goes twice from then on, and
// nobody hears that every seventh packet is lost, on either side.
func TestLineLosesSome(t *testing.T) {
	s, l, card, p := lineCall(t)
	go p.speak(false)
	l.dial(t, p)
	time.Sleep(time.Second)
	both(t, "at first", card, p)
	p.mu.Lock()
	if p.pts["audio 97"] != 0 || p.pts["audio 111"] == 0 {
		t.Errorf("before anything was lost we sent %v", p.pts)
	}
	voice := p.ssrc
	p.mu.Unlock()
	p.twice.Store(true)
	if err := p.pc.WriteRTCP([]rtcp.Packet{&rtcp.ReceiverReport{SSRC: 1, Reports: []rtcp.ReceptionReport{{SSRC: voice, FractionLost: 36}}}}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	both(t, "every seventh is lost", card, p)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pts["audio 97"] < 50 {
		t.Errorf("we sent %v", p.pts)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if st := s.stats; st.audioSaved < 8 || st.audioLost-st.audioSaved > 2 {
		t.Errorf("we lost %d of theirs and found %d again", st.audioLost, st.audioSaved)
	}
}

// A description without Opus gets silence, not a guess.
func TestLineWithoutOpusIsMute(t *testing.T) {
	const head = "v=0\r\nm=audio 9 RTP/SAVP "
	for sdp, want := range map[string]uint8{
		head + "102 13\r\na=rtpmap:102 OPUS/48000/2\r\na=rtpmap:13 CN/8000\r\n":            102,
		head + "111\r\na=rtpmap:111 SIREN/16000\r\n":                                       0,
		head + "0 8\r\na=rtpmap:111 opus/48000/2\r\n":                                      0, // described, not offered
		"v=0\r\nm=audio 0 RTP/SAVP 111\r\na=rtpmap:111 opus/48000/2\r\n":                   0,
		head + "0\r\nm=video 9 RTP/SAVP 111\r\na=rtpmap:111 opus/48000/2\r\n":              0,
		"v=0\nm=video 9 RTP/SAVP 107\nm=audio 9 RTP/SAVP 9 96\na=rtpmap:96 opus/48000/2\n": 96,
	} {
		if n := opusNumber(sdp); n != want {
			t.Errorf("Opus is %d, want %d, in %q", n, want, sdp)
		}
	}
	v := &voiceTrack{number: 111}
	v.agree(head + "0 8\r\n")
	if err := v.send([]byte{0xf8}); !errors.Is(err, errNoVoice) {
		t.Errorf("sent without a number: %v", err)
	}
}

// burstCard is a microphone on a computer that is too busy: its sound comes
// late, and then all at once.
type burstCard struct {
	voiceCard
	every time.Duration
	late  atomic.Int64 // the longest it was held up beyond that
}

func (c *burstCard) Start(capture, playback func([]int16)) error {
	go func() {
		out := make([]int16, sampleRate/100*playChannels)
		last := time.Now()
		for n, began := 0, time.Now(); ; {
			select {
			case <-c.stop:
				return
			case at := <-time.After(c.every):
				c.late.Store(max(c.late.Load(), int64(max(time.Since(at), time.Since(last)-c.every))))
				last = time.Now()
			}
			in := make([]int16, int(time.Since(began).Seconds()*sampleRate)-n)
			for i := range in {
				in[i] = int16(6000 * math.Sin(2*math.Pi*c.hz*float64(n)/sampleRate))
				n++
			}
			capture(in)
			playback(out)
		}
	}()
	return nil
}

// A late microphone is waited for: silence in place of its words cuts them
// up, and the words come all the same, more sound than there is time for.
func TestLateMicrophoneIsWaitedFor(t *testing.T) {
	for _, every := range []time.Duration{130 * time.Millisecond, 600 * time.Millisecond} {
		t.Run(every.String(), func(t *testing.T) { lateMicrophone(t, every) })
	}
}

func lateMicrophone(t *testing.T, every time.Duration) {
	l, card := &scripted{do: make(chan func()), up: make(chan struct{})}, &burstCard{voiceCard: voiceCard{hz: ourHz, stop: make(chan struct{})}, every: every}
	s, err := Join(context.Background(), Options{Client: lineRooms{}, SelfID: "U1", Device: card, Logf: t.Logf, Line: func(string) Line { return l }}, "D1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Leave() })
	<-l.up
	p := newThem(t)
	l.dial(t, p)
	for end := time.Now().Add(10 * time.Second); len(p.heard()) == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("they never hear us")
		}
	}
	for tries := 5; ; tries-- {
		time.Sleep(500 * time.Millisecond)
		p.heard()
		card.late.Store(0)
		began := time.Now()
		time.Sleep(3 * time.Second)
		pcm := p.heard()
		much := float64(len(pcm)) / sampleRate / time.Since(began).Seconds()
		at, rest := steady(pcm, ourHz)
		if much <= 1.25 && much >= .8 && at >= -30 && rest <= at-15 {
			return
		}
		if late := time.Duration(card.late.Load()); tries > 1 && late > 100*time.Millisecond { // the computer itself stopped: nothing is told by that
			t.Logf("held up for %v, and %.2f seconds of sound a second", late, much)
			continue
		}
		t.Fatalf("%.2f seconds of sound a second; they hear %.0f dB of us and %.0f of noise", much, at, rest)
	}
}

// Both sides are this program, and one looks for another way: twice, since the
// second time starts from what the first one left.
func TestLineBetweenTwoOfUs(t *testing.T) {
	join := func(hz float64) (*Session, *scripted, *voiceCard) {
		l, card := &scripted{do: make(chan func()), up: make(chan struct{})}, &voiceCard{hz: hz, stop: make(chan struct{})}
		s, err := Join(context.Background(), Options{Client: lineRooms{}, SelfID: "U1", Device: card, Logf: t.Logf, Line: func(string) Line { return l }}, "D1")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Leave)
		<-l.up
		return s, l, card
	}
	_, a, ears := join(ourHz)
	_, b, theirs := join(theirHz)
	ctx := context.Background()
	hear := func(when string) {
		t.Helper()
		for range 6 {
			ears.heard()
			theirs.heard()
			time.Sleep(time.Second)
			us, _ := steady(ears.heard(), theirHz)
			them, _ := steady(theirs.heard(), ourHz)
			if us > -30 && them > -30 {
				return
			}
		}
		t.Fatalf("%s: they don't hear each other", when)
	}
	step := func(first *scripted, make func() (string, error), done func(string) error, second *scripted) {
		t.Helper()
		var offer, answer string
		var err error
		first.on(func() { offer, err = make() })
		if err == nil {
			second.on(func() { answer, err = second.leg.Accept(ctx, nil, offer, Mids{}, true); second.leg.Connected() })
		}
		if err == nil {
			first.on(func() { err = done(answer) })
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	step(a, func() (string, error) { return a.leg.Offer(ctx, nil, true, 0) }, func(s string) error { defer a.leg.Connected(); return a.leg.Answer(s) }, b)
	hear("at first")
	mine, other := a.leg.cur, b.leg.cur
	step(a, func() (string, error) { return a.leg.Restart(ctx) }, func(s string) error { return a.leg.Reanswered(s) }, b)
	hear("after one looked for another way")
	step(b, func() (string, error) { return b.leg.Restart(ctx) }, func(s string) error { return b.leg.Reanswered(s) }, a)
	hear("after the other did")
	if a.leg.cur != mine || b.leg.cur != other {
		t.Error("it is another connection")
	}
}
