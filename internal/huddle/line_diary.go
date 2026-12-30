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
	var out, in, lost, saved, pics, keys, asks, bytes int64
	at := time.Now()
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
		s.stats.outPeak, s.stats.inPeak, s.stats.theirLost, s.stats.theirJitter = 0, 0, 0, 0
		s.mu.Unlock()
		sent, got := st.audioOut-out, st.audioIn-in
		if phase == Connected || last {
			if stopped := heard && got == 0; n < 6 || n%12 == 0 || stopped || last {
				late, most, drop := s.mic.pauses()
				s.logf("huddle: sound: sent %d (peak %d dB, muted %v), heard %d (peak %d dB), lost %d and found %d of them again; microphone up to %d ms late, %d waiting, %d lost", sent, decibels(st.outPeak), muted, got, decibels(st.inPeak), st.audioLost-lost, st.audioSaved-saved,
					late.Milliseconds(), most, drop)
				top, gain, held := s.apm.meters()
				s.logf("huddle: sound: the microphone peaks at %d dB, gain %.0f dB, held back up to %.0f dB; they lost %.1f%%, jitter %d ms, round trip %d ms; the speakers ran dry %d times", decibels(top), gain, held,
					st.theirLost*100, st.theirJitter.Milliseconds(), st.roundTrip.Milliseconds(), speakersDry.Swap(0))
				if c := &s.cam.h264Pub; c.sent.Load() != pics {
					s.logf("huddle: camera: %d pictures, %d of them whole, asked for %d times, %d kbit/s of %d", c.sent.Load()-pics, c.keys.Load()-keys, c.asks.Load()-asks, (c.bytes.Load()-bytes)*8/1000/max(1, int64(time.Since(at).Seconds())), c.rate()/1000)
					pics, keys, asks, bytes = c.sent.Load(), c.keys.Load(), c.asks.Load(), c.bytes.Load()
				}
				at = time.Now()
				out, in, lost, saved = st.audioOut, st.audioIn, st.audioLost, st.audioSaved
			}
			heard = got > 0
		}
		if last {
			return
		}
	}
}
