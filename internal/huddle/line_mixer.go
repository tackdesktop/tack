package huddle

import (
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v4"
)

// Video through a service's mixer, in a call between several people. The
// connection has a line for the viewer's camera, one for the screen, both
// ready from its first offer, and seats: lines that each bring one person's
// camera. The Line asks the mixer who comes on which seat, and says it here.

// kept is a video line's sending side that lives as long as its connection.
// Nothing goes out on it until something sends.
type kept struct {
	track  *webrtc.TrackLocalStaticSample
	sender *webrtc.RTPSender
	trans  *webrtc.RTPTransceiver
	to     atomic.Pointer[h264Pub] // who answers the mixer's requests
}

func keep(pc *webrtc.PeerConnection, name string) (*kept, error) {
	k := &kept{}
	var err error
	if k.track, err = webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264, ClockRate: 90000, SDPFmtpLine: lineH264}, name, "clack"); err != nil {
		return nil, err
	}
	if k.trans, err = pc.AddTransceiverFromTrack(k.track, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionSendrecv}); err != nil {
		return nil, err
	}
	k.sender = k.trans.Sender()
	go func() {
		for {
			pkts, _, err := k.sender.ReadRTCP()
			if err != nil {
				if closed(err) {
					return
				}
				continue
			}
			if p := k.to.Load(); p != nil {
				p.feedback(pkts, ssrcOf(k.sender))
			}
		}
	}()
	return k, nil
}

// seat is a line of the mixer's and whose picture comes on it.
type seat struct {
	screen bool
	user   string // "" nobody
	sink   *videoSink
}

// addMixerVideo gives an offer's connection the lines of a call between
// several people.
func (p *legPeer) addMixerVideo(seats int) error {
	var err error
	if p.sendCamera, err = keep(p.pc, "camera"); err != nil {
		return err
	}
	p.camera = p.sendCamera.trans
	for range seats {
		t, err := p.pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly})
		if err != nil {
			return err
		}
		p.seats = append(p.seats, t)
	}
	if p.sendScreen, err = keep(p.pc, "screen"); err != nil {
		return err
	}
	p.screen = p.sendScreen.trans
	return nil
}

// Show says whose camera, or screen, comes on line mid from now on; user is
// "" for nobody. Say nobody before asking the mixer for someone else: the
// last pictures of one must not pass for the other's.
func (l *Leg) Show(mid, user string) {
	s := l.s
	s.mu.Lock()
	st := s.seats[mid]
	if st == nil || st.user == user {
		s.mu.Unlock()
		return
	}
	s.unseat(st)
	st.user = user
	s.seated(st)
	s.mu.Unlock()
	s.changed()
}

// Spoke is when each person was last heard.
func (l *Leg) Spoke() map[string]time.Time {
	l.s.mu.Lock()
	defer l.s.mu.Unlock()
	out := map[string]time.Time{}
	for _, p := range l.s.people {
		out[p.UserID] = p.SpokeAt
	}
	return out
}

func (st *seat) key() string {
	k := lineAttendee(st.user)
	if st.screen {
		k += "#content"
	}
	return k
}

// seated shows the seat's picture as its person's. mu is held.
func (s *Session) seated(st *seat) {
	if st.user == "" || st.sink == nil {
		return
	}
	s.keyFor(lineAttendee(st.user), st.user)
	st.sink.begin()
	s.sinks[st.key()] = st.sink
	s.shows(st, true)
}

// unseat takes the seat's picture off its person. mu is held.
func (s *Session) unseat(st *seat) {
	if st.user == "" || st.sink == nil {
		return
	}
	st.sink.idle.Store(true)
	if k := st.key(); s.sinks[k] == st.sink {
		delete(s.sinks, k)
		s.shows(st, false)
	}
}

func (s *Session) shows(st *seat, on bool) {
	p := s.people[s.byAtt[lineAttendee(st.user)]]
	switch {
	case p == nil:
	case st.screen:
		p.Sharing = on
	default:
		p.Camera = on
	}
}

// recvSeat decodes a seat's line while somebody is on it.
func (l *Leg) recvSeat(track *webrtc.TrackRemote, mid string, p *legPeer) {
	s := l.s
	v := &videoSink{key: mid, ssrc: uint32(track.SSRC()), pc: p.pc, notify: s.pictured, logf: s.logf}
	v.idle.Store(true)
	s.mu.Lock()
	st := p.seated[mid]
	if st == nil {
		s.mu.Unlock()
		return
	}
	s.unseat(st)
	st.sink = v
	s.seated(st)
	s.mu.Unlock()
	s.changed()
	v.run(track, p.done)
	s.mu.Lock()
	if st.sink == v {
		s.unseat(st)
		st.sink = nil
	}
	s.mu.Unlock()
	s.changed()
}
