package huddle

import (
	"math"
	"time"

	"github.com/pion/webrtc/v4"
)

// The call's own record in the log: enough to tell from it alone which side
// went quiet and why. Kinds and counts, never an address or who it was.

// route says by which kinds of address a connection goes.
func route(pc *webrtc.PeerConnection) string {
	pair, err := pc.SCTP().Transport().ICETransport().GetSelectedCandidatePair()
	if err != nil || pair == nil {
		return "by an unknown way"
	}
	return pair.Local.Typ.String() + " to " + pair.Remote.Typ.String() + " over " + pair.Local.Protocol.String()
}

func decibels(level float64) int { return int(math.Round(20 * math.Log10(max(level, 1e-5)))) }

// diary writes down what went each way: soon after the start, then now and
// then, and whenever a side goes from sound to none.
func (s *Session) diary(done <-chan struct{}) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	var out, in, lost int64
	heard := false
	for n := 0; ; n++ {
		last := false
		select {
		case <-done:
			last = true
		case <-t.C:
		}
		s.mu.Lock()
		st, muted, phase := s.stats, s.muted, s.phase
		s.stats.outPeak, s.stats.inPeak = 0, 0
		s.mu.Unlock()
		sent, got := st.audioOut-out, st.audioIn-in
		if phase == Connected || last {
			if stopped := heard && got == 0; n < 6 || n%12 == 0 || stopped || last {
				s.logf("huddle: sound: sent %d (peak %d dB, muted %v), heard %d (peak %d dB), lost %d", sent, decibels(st.outPeak), muted, got, decibels(st.inPeak), st.audioLost-lost)
				out, in, lost = st.audioOut, st.audioIn, st.audioLost
			}
			heard = got > 0
		}
		if last {
			return
		}
	}
}
