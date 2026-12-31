package huddle

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v4"
)

// A Line carries a huddle's audio over a call service other than Chime. Its
// rooms.join answers a signaling URL starting with LineScheme, and
// Options.Line makes the Line. The session keeps everything the service
// doesn't care about: the sound card, the microphone's processing, the codec
// and the peer connection.
type Line interface {
	// Run places or answers the call and stays until it ends. When ctx
	// ends the viewer hung up. A nil error is a normal end,
	// which closes the huddle without a word.
	Run(ctx context.Context, leg *Leg) error
	SetMuted(muted bool)
}

// HandLine is a Line whose call can tell the others of a raised hand and of
// reactions. The session offers nothing a call can't carry.
type HandLine interface {
	// Carries says which of the two this call takes. Before it is known,
	// which is until the call goes through, both are.
	Carries() (hand, reactions bool)
	// RaiseHand puts the viewer's hand up, or down, and waits for the answer.
	RaiseHand(up bool) error
	React(emoji string) error
	// Reacts reports whether emoji can be sent as a reaction.
	Reacts(emoji string) bool
}

// LineScheme starts the signaling URL of a room carried by a Line.
const LineScheme = "line:"

// errLineVideo: this call's connection carries sound only.
var errLineVideo = errors.New("este huddle só tem som: a câmera e a tela ainda não estão prontas nele")

// CallError is an end of a Line's call to tell the viewer about, in words.
type CallError struct{ Title, Text string }

func (e *CallError) Error() string { return "huddle: " + e.Title }

// ErrNoAnswer is the end of a call that wasn't answered.
var ErrNoAnswer = errors.New("huddle: nobody answered")

// relayed tells once that a relay answered.
type relayed struct {
	ch   chan struct{}
	once sync.Once
}

// ICEServer is a relay for a Line's audio.
type ICEServer = webrtc.ICEServer

// LinePerson is someone in the call besides the viewer.
type LinePerson struct {
	User  string
	Muted bool
	// Hand is their place among the raised hands, 0 when theirs is down.
	Hand int64
	// Source is their sound's number in the mix the call sends, 0 unknown.
	Source uint32
}

// Leg is the session's side of a Line.
type Leg struct {
	s    *Session
	next *legPeer // offered, its answer still to come
	cur  *legPeer
}

type legPeer struct {
	pc    *webrtc.PeerConnection
	track *voiceTrack
	done  chan struct{}
	relay atomic.Pointer[relayed]
	asked string       // Reoffer's, until it is answered or withdrawn
	alone bool         // Restart dropped their addresses, and none came since
	began atomic.Int64 // connecting, in Unix nanoseconds

	api            *webrtc.API
	camera, screen *webrtc.RTPTransceiver // nil without video

	// a mixer's (line_mixer.go)
	sendCamera, sendScreen *kept
	seats                  []*webrtc.RTPTransceiver
	seated                 map[string]*seat // by line; under the session's mu
}

func (p *legPeer) close() {
	if p != nil {
		close(p.done)
		_ = p.pc.Close()
	}
}

func (l *Leg) peer(servers []ICEServer) (*legPeer, error) {
	api, err := newAPI(true)
	if err != nil {
		return nil, err
	}
	pc, err := api.NewPeerConnection(webrtc.Configuration{BundlePolicy: webrtc.BundlePolicyMaxBundle, SDPSemantics: webrtc.SDPSemanticsUnifiedPlan, ICEServers: servers})
	if err != nil {
		return nil, err
	}
	p := &legPeer{api: api, pc: pc, track: &voiceTrack{logf: l.s.logf}, done: make(chan struct{})}
	p.relay.Store(&relayed{ch: make(chan struct{})})
	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c != nil && c.Typ == webrtc.ICECandidateTypeRelay {
			r := p.relay.Load()
			r.once.Do(func() { close(r.ch) })
		}
	})
	voice, err := pc.AddTrack(p.track)
	if err != nil {
		_ = pc.Close()
		return nil, err
	}
	go l.s.hearReports(voice, p.track.losing)
	pc.OnTrack(func(t *webrtc.TrackRemote, r *webrtc.RTPReceiver) {
		l.s.logf("huddle: remote %s track, codec %s", t.Kind(), t.Codec().MimeType)
		switch mid := p.midOf(r); {
		case t.Kind() == webrtc.RTPCodecTypeAudio:
			go l.s.recvAudio(t, p.track.speaks, p.done)
		case p.seated != nil:
			go l.recvSeat(t, mid, p)
		default:
			go l.recvVideo(t, r, p)
		}
	})
	pc.OnICEConnectionStateChange(func(st webrtc.ICEConnectionState) {
		if b := p.began.Load(); b != 0 && st != webrtc.ICEConnectionStateClosed {
			l.s.logf("huddle: the way to them is %s after %v", st, time.Since(time.Unix(0, b)).Round(10*time.Millisecond))
		}
	})
	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		switch st {
		case webrtc.PeerConnectionStateConnecting:
			p.began.Store(time.Now().UnixNano())
		case webrtc.PeerConnectionStateConnected:
			l.s.logf("huddle: peer connection connected in %v, %s", time.Since(time.Unix(0, p.began.Load())).Round(10*time.Millisecond), route(pc))
			return
		}
		l.s.logf("huddle: peer connection %s", st)
	})
	return p, nil
}

// How long a relay that doesn't answer holds a description. It rings meanwhile
// for an offer; who picks up is waited for, and what comes later is said again.
// Once there was sound it isn't, and the way that is looked for may need it.
const (
	offerWaits  = 4 * time.Second
	answerWaits = 2 * time.Second
	relayTail   = 250 * time.Millisecond // more of them come right after the first
)

// local sets the description made by create and, when the other side needs
// our addresses (direct), waits at most so long for them.
func (l *Leg) local(ctx context.Context, p *legPeer, direct bool, most time.Duration, create func() (webrtc.SessionDescription, error)) (string, error) {
	d, err := create()
	if err != nil {
		return "", err
	}
	pc := p.pc
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(d); err != nil {
		return "", err
	}
	if direct {
		if err := p.gather(ctx, gathered, most); err != nil {
			return "", err
		}
	}
	ld := pc.LocalDescription()
	if ld == nil {
		return "", errors.New("huddle: peer connection closed during ICE gathering")
	}
	p.track.mu.Lock()
	defer p.track.mu.Unlock()
	return onlyVoice(ld.SDP, p.track.number, p.track.red), nil
}

// gather waits for our addresses: all of them, or a relay and what came right
// after it. One that never answers must not hold the call.
func (p *legPeer) gather(ctx context.Context, all <-chan struct{}, within time.Duration) error {
	most := time.After(within)
	relay := p.relay.Load().ch
	for {
		select {
		case <-all:
			return nil
		case <-relay:
			relay, most = nil, time.After(relayTail)
		case <-most:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Restart is Reoffer with a new way to the other side, for when the one there
// was is gone, as after a change of network. Nothing is heard until it is
// answered.
func (l *Leg) Restart(ctx context.Context) (string, error) {
	p := l.cur
	if p == nil {
		return "", errors.New("huddle: no connection to change")
	}
	p.relay.Store(&relayed{ch: make(chan struct{})})
	p.alone = true
	if _, err := p.pc.CreateOffer(&webrtc.OfferOptions{ICERestart: true}); err != nil {
		return "", err
	}
	if err := p.gather(ctx, webrtc.GatheringCompletePromise(p.pc), offerWaits); err != nil {
		return "", err
	}
	return l.Reoffer(ctx)
}

// Lost says whether the sound's way is gone and is being looked for again.
func (l *Leg) Lost(lost bool) {
	s := l.s
	s.mu.Lock()
	was := s.phase
	switch {
	case lost && was == Connected:
		s.phase = Reconnecting
	case !lost && was == Reconnecting:
		s.phase = Connected
	}
	moved := s.phase != was
	s.mu.Unlock()
	if moved && !lost {
		s.cam.fit.forget() // it is another way, with room for more or less
		if c := s.lineShare.Load(); c != nil {
			c.fit.forget()
		}
		s.freshPicture()
	}
	if moved {
		s.changed()
	}
}

// Offer makes a new connection and returns its offer. The one before keeps
// playing until Answer. direct is a call straight to someone: it offers our
// own addresses, and a line for the camera and one for the screen. Through a
// mixer those come with seats lines for the others' cameras, or with 0 there
// is only sound.
func (l *Leg) Offer(ctx context.Context, servers []ICEServer, direct bool, seats int) (string, error) {
	p, err := l.peer(servers)
	if err != nil {
		return "", err
	}
	switch {
	case direct:
		err = p.addVideo()
	case seats > 0:
		err = p.addMixerVideo(seats)
	}
	if err != nil {
		_ = p.pc.Close()
		return "", err
	}
	l.next.close()
	l.next = p
	sdp, err := l.local(ctx, p, direct, offerWaits, func() (webrtc.SessionDescription, error) { return p.pc.CreateOffer(nil) })
	if m := p.mids(); err == nil && len(m.Seats) > 0 {
		p.seated = map[string]*seat{m.Screen: {screen: true}}
		for _, mid := range m.Seats {
			p.seated[mid] = &seat{}
		}
	}
	return sdp, err
}

// Unoffer takes the last Offer back.
func (l *Leg) Unoffer() {
	l.next.close()
	l.next = nil
}

// Answer completes the last Offer.
func (l *Leg) Answer(sdp string) error {
	if l.next == nil {
		return errors.New("huddle: an answer without an offer")
	}
	if err := l.next.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: sdp}); err != nil {
		return fmt.Errorf("huddle: answer: %w", err)
	}
	l.next.track.agree(sdp)
	l.swap()
	return nil
}

// Accept answers the other side's offer: on the connection there is when it
// continues that one, else on a new one. m are the offer's lines.
func (l *Leg) Accept(ctx context.Context, servers []ICEServer, offer string, m Mids, direct bool) (string, error) {
	remote := webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}
	if l.cur != nil {
		if rd := l.cur.pc.RemoteDescription(); rd != nil && (after(offer, "a=ice-ufrag:") == after(rd.SDP, "a=ice-ufrag:") || direct && continues(offer, rd.SDP) && l.cur.pc.ConnectionState() != webrtc.PeerConnectionStateClosed) {
			l.Withdraw()
			most := relayTail                                                                 // what there is to say was said, or is on its way
			if l.cur.alone || after(offer, "a=ice-ufrag:") != after(rd.SDP, "a=ice-ufrag:") { // our addresses are gathered again
				l.cur.relay.Store(&relayed{ch: make(chan struct{})})
				most = offerWaits
			}
			if err := l.cur.pc.SetRemoteDescription(remote); err != nil {
				return "", fmt.Errorf("huddle: offer: %w", err)
			}
			l.cur.alone = false
			l.cur.track.agree(offer)
			if l.cur.find(m); l.cur.camera != nil && !l.s.lineVideo.Load() {
				l.attachVideo() // the other side brought the video lines now
			}
			defer l.s.freshPicture()
			return l.local(ctx, l.cur, direct, most, func() (webrtc.SessionDescription, error) { return l.cur.pc.CreateAnswer(nil) })
		}
	}
	p, err := l.peer(servers)
	if err != nil {
		return "", err
	}
	l.next.close()
	l.next = p
	if err := p.pc.SetRemoteDescription(remote); err != nil {
		return "", fmt.Errorf("huddle: offer: %w", err)
	}
	p.track.agree(offer)
	p.find(m)
	most := answerWaits
	if l.cur != nil {
		most = offerWaits
	}
	sdp, err := l.local(ctx, p, direct, most, func() (webrtc.SessionDescription, error) { return p.pc.CreateAnswer(nil) })
	if err != nil {
		return "", err
	}
	l.swap()
	return sdp, nil
}

// continues: offer looks for another way for the connection that was described
// by before (an ICE restart). The credentials are others then, and the session
// and its key the same. Only between two people: a mixer may have one key for
// all it does.
func continues(offer, before string) bool {
	session := func(sdp string) string { id, _, _ := strings.Cut(after(sdp, "o=- "), " "); return id }
	return after(offer, "a=fingerprint:") != "" && after(offer, "a=fingerprint:") == after(before, "a=fingerprint:") && session(offer) == session(before)
}

// after is the rest of the first line with name.
func after(sdp, name string) string {
	_, rest, _ := strings.Cut(sdp, name)
	v, _, _ := strings.Cut(rest, "\n")
	return strings.TrimSpace(v)
}

func (l *Leg) swap() {
	s := l.s
	old := l.cur
	l.cur, l.next = l.next, nil
	s.wmu.Lock()
	s.pc, s.audio = l.cur.pc, l.cur.track.send
	s.wmu.Unlock()
	s.mu.Lock()
	for _, st := range s.seats {
		s.unseat(st)
	}
	s.seats = l.cur.seated
	s.mu.Unlock()
	l.attachVideo()
	old.close()
}

// Connected says the call was answered.
func (l *Leg) Connected() {
	s := l.s
	s.mu.Lock()
	rang := s.phase == Connecting
	s.phase, s.ringing = Connected, false
	s.mu.Unlock()
	if rang {
		s.play.playLocal(nil, false)
	}
	s.freshPicture()
	s.changed()
}

// freshPicture has what the viewer sends start with a picture that needs no
// other: whoever watches may have started over.
func (s *Session) freshPicture() {
	s.cam.start()
	if sh := s.lineShare.Load(); sh != nil {
		sh.start()
	}
}

// Refresh is the other side asking for that, by the call's service.
func (l *Leg) Refresh() {
	s := l.s
	s.cam.asks.Add(1)
	s.cam.keyReq.Store(true)
	if sh := s.lineShare.Load(); sh != nil {
		sh.keyReq.Store(true)
	}
}

// Muted reports the viewer's microphone.
func (l *Leg) Muted() bool {
	l.s.mu.Lock()
	defer l.s.mu.Unlock()
	return l.s.muted
}

// People sets who is in the call besides the viewer.
func (l *Leg) People(who []LinePerson) {
	s := l.s
	s.mu.Lock()
	in := map[string]bool{}
	s.voices = map[uint32]string{}
	for _, w := range who {
		if w.Source != 0 {
			s.voices[w.Source] = w.User
		}
		if w.User == s.o.SelfID {
			continue
		}
		in[w.User] = true
		p := s.person(w.User)
		p.InMedia, p.Muted = true, w.Muted
		if up := w.Hand != 0; up != isHand(p.Sticker) {
			p.Sticker, p.StickerAt = "", time.Time{}
			if up {
				p.Sticker, p.StickerAt = RaisedHand, time.Now()
			}
		}
		p.StickerTS = w.Hand
		delete(s.invites, w.User)
	}
	keep := s.order[:0]
	for _, u := range s.order {
		if p := s.people[u]; in[u] || p.Self || !p.InMedia {
			keep = append(keep, u)
		} else {
			delete(s.people, u)
		}
	}
	s.order = keep
	s.mu.Unlock()
	s.changed()
}

// Reacted shows someone's reaction.
func (l *Leg) Reacted(user, emoji string) {
	s := l.s
	s.mu.Lock()
	p := s.people[user]
	if p == nil || p.Self {
		s.mu.Unlock()
		return
	}
	p.Reaction, p.ReactedAt = emoji, time.Now()
	s.pushEventLocked("SEND_REACTION", user, emoji)
	s.mu.Unlock()
	s.changed()
}

// HandLowered is someone else having lowered the viewer's hand.
func (l *Leg) HandLowered() {
	l.s.mu.Lock()
	up := isHand(l.s.sticker)
	l.s.mu.Unlock()
	if up {
		l.s.setSticker("")
	}
}

// HandRaised is the call having the viewer's hand up: raised on another device, or
// here when nobody could tell.
func (l *Leg) HandRaised() {
	l.s.mu.Lock()
	up := isHand(l.s.sticker)
	l.s.mu.Unlock()
	if !up {
		l.s.setSticker(RaisedHand)
	}
}

// Silenced is the call having muted the viewer: their microphone goes off here
// too, and they are told, as when somebody mutes them in Slack.
func (l *Leg) Silenced() {
	s := l.s
	s.mu.Lock()
	was, self := s.muted, s.join.Attendee.AttendeeID
	s.mu.Unlock()
	if was {
		return
	}
	s.SetMuted(true)
	if s.o.OnPeer != nil {
		m := &PeerMessage{MuteRequest: &MuteRequest{PeerID: self}}
		s.o.OnPeer(PeerEvent{Topic: TopicData, Message: m, Kind: m.Kind(), SelfAttendeeID: self})
	}
}

// Speaking marks user as speaking now.
func (l *Leg) Speaking(users ...string) {
	s := l.s
	s.mu.Lock()
	for _, u := range users {
		if p := s.people[u]; p != nil {
			p.SpokeAt = time.Now()
		}
	}
	s.mu.Unlock()
	s.changed()
}

// Inbound is how many audio packets arrived and how loud the last one was.
func (l *Leg) Inbound() (packets int64, level float64) {
	l.s.mu.Lock()
	defer l.s.mu.Unlock()
	return l.s.stats.audioIn, l.s.stats.inLevel
}

// State is the audio connection's: "connected" when sound can flow.
func (l *Leg) State() string {
	if l.cur == nil {
		return "new"
	}
	return l.cur.pc.ConnectionState().String()
}

// Open reports a way through to the other side, over which the keys may still
// have to be agreed on.
func (l *Leg) Open() bool {
	if l.cur == nil {
		return false
	}
	st := l.cur.pc.ICEConnectionState()
	return st == webrtc.ICEConnectionStateConnected || st == webrtc.ICEConnectionStateCompleted
}

// Tries counts what was tried to reach the other side, for the log.
func (l *Leg) Tries() string {
	if l.cur == nil {
		return "no connection"
	}
	var pairs, open, chosen int
	var asked, heard, theirs uint64
	for _, st := range l.cur.pc.GetStats() {
		if p, ok := st.(webrtc.ICECandidatePairStats); ok {
			pairs++
			asked, heard, theirs = asked+p.RequestsSent, heard+p.ResponsesReceived, theirs+p.RequestsReceived
			if p.State == webrtc.StatsICECandidatePairStateSucceeded {
				open++
			}
			if p.Nominated {
				chosen++
			}
		}
	}
	return fmt.Sprintf("%d ways, %d open, %d chosen; we asked %d times, they answered %d and asked %d", pairs, open, chosen, asked, heard, theirs)
}

func (s *Session) runLine() {
	done := make(chan struct{})
	go s.sendAudio(done)
	go s.diary(done)
	leg := &Leg{s: s}
	err := s.line.Run(s.ctx, leg)
	s.play.playLocal(nil, false)
	close(done)
	s.within("closing the connection", func() { leg.next.close(); leg.cur.close() })
	s.wmu.Lock()
	s.pc = nil
	s.wmu.Unlock()
	if s.ctx.Err() != nil {
		return
	}
	s.finish(err)
}
