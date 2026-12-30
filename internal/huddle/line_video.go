package huddle

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v4"
)

// The camera and the screen on a Line: two video lines next to the sound, on
// a connection straight to one other person. line_mixer.go has the lines of
// a call between several.

// VideoLine is a Line that carries video.
type VideoLine interface {
	Line
	// Renegotiate tells the other side what the viewer sends now, on the
	// connection there is. It returns once they answered.
	Renegotiate() error
}

// Mids are a connection's lines by what they carry; "" for one it doesn't
// have. Seats are the ones for other people's cameras.
type Mids struct {
	Audio, Camera, Screen string
	Seats                 []string
}

// addVideo gives an offer's connection its two video lines.
func (p *legPeer) addVideo() error {
	for _, t := range []**webrtc.RTPTransceiver{&p.camera, &p.screen} {
		v, err := p.pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly})
		if err != nil {
			return err
		}
		*t = v
	}
	return nil
}

// find takes the video lines out of the other side's offer.
func (p *legPeer) find(m Mids) {
	for _, t := range p.pc.GetTransceivers() {
		switch mid := t.Mid(); {
		case mid == "":
		case mid == m.Camera:
			p.camera = t
		case mid == m.Screen:
			p.screen = t
		}
	}
}

func (p *legPeer) midOf(r *webrtc.RTPReceiver) string {
	for _, t := range p.pc.GetTransceivers() {
		if t.Receiver() == r {
			return t.Mid()
		}
	}
	return ""
}

func (p *legPeer) mids() Mids {
	var m Mids
	for _, t := range p.pc.GetTransceivers() {
		switch {
		case t == p.camera:
			m.Camera = t.Mid()
		case t == p.screen:
			m.Screen = t.Mid()
		case slices.Contains(p.seats, t):
			m.Seats = append(m.Seats, t.Mid())
		case t.Kind() == webrtc.RTPCodecTypeAudio && m.Audio == "":
			m.Audio = t.Mid()
		}
	}
	return m
}

// Mids are the lines of the connection being offered, else of the one there
// is.
func (l *Leg) Mids() Mids {
	switch {
	case l.next != nil:
		return l.next.mids()
	case l.cur != nil:
		return l.cur.mids()
	}
	return Mids{}
}

// Sends is what the viewer sends besides sound.
func (l *Leg) Sends() (camera, screen bool) {
	c := &l.s.cam
	c.mu.Lock()
	camera = c.sender != nil
	c.mu.Unlock()
	return camera, l.s.lineShare.Load() != nil
}

// Reoffer offers again on the connection there is, after what is sent
// changed. The connection itself doesn't know until the answer is there: an
// offer it was told of can't be taken back (pion has no rollback), and the
// other side may refuse it, or be making its own.
func (l *Leg) Reoffer(context.Context) (string, error) {
	if l.cur == nil {
		return "", errors.New("huddle: no connection to change")
	}
	o, err := l.cur.pc.CreateOffer(nil)
	if err != nil {
		return "", err
	}
	l.cur.asked = o.SDP
	l.cur.track.mu.Lock()
	defer l.cur.track.mu.Unlock()
	return onlyVoice(o.SDP, l.cur.track.number, l.cur.track.red), nil
}

// Reanswered completes Reoffer.
func (l *Leg) Reanswered(sdp string) error {
	if l.cur == nil {
		return errors.New("huddle: no connection to change")
	}
	offer := webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: l.cur.asked}
	if offer.SDP == "" {
		return errors.New("huddle: an answer to an offer taken back")
	}
	l.cur.asked = ""
	if rd := l.cur.pc.RemoteDescription(); rd != nil && after(rd.SDP, "a=fingerprint:") != after(sdp, "a=fingerprint:") {
		return errors.New("huddle: the answer is another connection's") // its key can't be agreed on in this one
	}
	if err := l.cur.pc.SetLocalDescription(offer); err != nil {
		return fmt.Errorf("huddle: our offer: %w", err)
	}
	if err := l.cur.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: sdp}); err != nil {
		return fmt.Errorf("huddle: answer: %w", err)
	}
	l.cur.alone = false
	l.cur.track.agree(sdp)
	return nil
}

// Asked reports a Reoffer that is still to be answered.
func (l *Leg) Asked() bool { return l.cur != nil && l.cur.asked != "" }

// Withdraw takes back a Reoffer the other side refused or crossed with its
// own.
func (l *Leg) Withdraw() {
	if l.cur != nil {
		l.cur.asked = ""
	}
}

// StopVideo is the call leaving the direct connection: whatever the viewer
// was showing goes off.
func (l *Leg) StopVideo() { l.s.dropLineVideo() }

func (s *Session) dropLineVideo() {
	if !s.lineVideo.Swap(false) {
		return
	}
	if s.CameraStatus().State != CameraOff {
		s.SetCamera(false)
	}
	if s.ShareStatus().State.Sharing() {
		s.StopShare()
	}
}

// ScreenTaken ends the viewer's screen share: someone else is about to show
// theirs, and there is one at a time.
func (l *Leg) ScreenTaken() {
	s := l.s
	c := s.lineShare.Swap(nil)
	if c == nil {
		return
	}
	c.up.Store(false)
	c.unhook(s)
	go func() {
		c.closeEncoder()
		s.StopShare()
	}()
}

// attachVideo points the camera at the connection that is now in use.
func (l *Leg) attachVideo() {
	s, p := l.s, l.cur
	_, can := s.line.(VideoLine)
	if !can || p.camera == nil {
		s.dropLineVideo()
		s.cam.mu.Lock()
		s.cam.pc, s.cam.trans, s.cam.sender, s.cam.kept = nil, nil, nil, nil
		s.cam.mu.Unlock()
		return
	}
	s.cameraAttach(p.api, p.pc, p.camera, p.sendCamera)
	s.lineScreen.Store(&lineSlot{p.api, p.pc, p.screen, p.sendScreen})
	s.lineVideo.Store(true)
}

type lineSlot struct {
	api   *webrtc.API
	pc    *webrtc.PeerConnection
	trans *webrtc.RTPTransceiver
	kept  *kept // a mixer's
}

// renegotiate tells the call's service about a camera that went on or off.
func (s *Session) renegotiate() error {
	if s.line == nil {
		return s.subscribe(false)
	}
	v, ok := s.line.(VideoLine)
	if !ok || !s.lineVideo.Load() {
		return errLineVideo
	}
	s.lineNeg.Lock()
	defer s.lineNeg.Unlock()
	for try := 1; ; try++ {
		err := v.Renegotiate()
		if !errors.Is(err, ErrCrossed) || try == 5 {
			return err
		}
		s.logf("huddle: both sides changed something at once, trying again")
		select { // not at the same time as theirs again
		case <-time.After(time.Duration(300+rand.IntN(700)) * time.Millisecond):
		case <-s.ctx.Done():
			return err
		}
	}
}

// ErrCrossed is Renegotiate's when the other side was changing something at
// that moment, and theirs went first.
var ErrCrossed = errors.New("huddle: the other side changed something at the same time")

// recvVideo shows a video line of the other person's.
func (l *Leg) recvVideo(track *webrtc.TrackRemote, recv *webrtc.RTPReceiver, p *legPeer) {
	s := l.s
	screen := false
	for _, t := range p.pc.GetTransceivers() {
		if t.Receiver() == recv {
			screen = t == p.screen
		}
	}
	who := ""
	for range 50 { // the picture may come before the service said who it is
		s.mu.Lock()
		for _, k := range s.order {
			if q := s.people[k]; !q.Self && q.InMedia {
				who = q.UserID
			}
		}
		if who != "" {
			s.keyFor(lineAttendee(who), who)
		}
		s.mu.Unlock()
		if who != "" {
			break
		}
		select {
		case <-p.done:
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
	key := lineAttendee(who)
	if screen {
		key += "#content"
	}
	v := &videoSink{key: key, ssrc: uint32(track.SSRC()), pc: p.pc, notify: s.pictured, logf: s.logf}
	shows := func(on bool) {
		q := s.people[s.byAtt[lineAttendee(who)]]
		switch {
		case q == nil:
		case screen:
			q.Sharing = on
		default:
			q.Camera = on
		}
	}
	s.mu.Lock()
	s.sinks[key] = v
	shows(true)
	s.mu.Unlock()
	s.changed()
	v.run(track, p.done)
	s.mu.Lock()
	if s.sinks[key] == v {
		delete(s.sinks, key)
		shows(false)
	}
	s.mu.Unlock()
	s.changed()
}

func lineAttendee(user string) string { return "line:" + user }

// lineShare is the viewer's screen on a Line's connection.
type lineShare struct {
	h264Pub
	slot   *lineSlot
	track  *webrtc.TrackLocalStaticSample
	sender *webrtc.RTPSender
	up     atomic.Bool
}

func (s *Session) lineShareOn() (*lineShare, error) {
	slot := s.lineScreen.Load()
	if slot == nil || slot.trans == nil || !s.lineVideo.Load() {
		return nil, errLineVideo
	}
	c := &lineShare{slot: slot}
	c.what, c.fps, c.bps, c.minBps, c.screen = "screen share", shareFPS, lineShareBitrate, shareMinBitrate, true
	var err error
	if k := slot.kept; k != nil {
		c.track, c.sender = k.track, k.sender
		k.to.Store(&c.h264Pub)
	} else {
		if c.track, err = webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264, ClockRate: 90000, SDPFmtpLine: lineH264}, "screen", "clack"); err != nil {
			return nil, err
		}
		if c.sender, err = slot.api.NewRTPSender(c.track, slot.pc.SCTP().Transport()); err != nil {
			return nil, err
		}
		if err := slot.trans.SetSender(c.sender, c.track); err != nil {
			return nil, err
		}
		go c.readRTCP(c.sender)
	}
	c.keyReq.Store(true)
	s.lineShare.Store(c)
	if err := s.renegotiate(); err != nil {
		s.lineShareOff()
		return nil, err
	}
	c.up.Store(true)
	c.start()
	return c, nil
}

// unhook takes the screen off its line. A mixer's line stays as it is.
func (c *lineShare) unhook(s *Session) {
	if k := c.slot.kept; k != nil {
		k.to.CompareAndSwap(&c.h264Pub, nil)
		return
	}
	if err := c.slot.pc.RemoveTrack(c.sender); err != nil {
		s.logf("huddle: screen share: remove track: %v", err)
	}
}

func (s *Session) lineShareOff() {
	c := s.lineShare.Swap(nil)
	if c == nil {
		return
	}
	c.up.Store(false)
	c.closeEncoder()
	c.unhook(s)
	if s.ctx.Err() == nil && s.lineVideo.Load() {
		if err := s.renegotiate(); err != nil {
			s.logf("huddle: screen share off: %v", err)
		}
	}
}

// lineH264 is the one video format a Line offers: what every client reads.
const lineH264 = "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f"
