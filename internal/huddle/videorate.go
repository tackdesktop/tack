package huddle

import (
	"sync"
	"time"

	"github.com/pion/rtcp"
)

// rateFit finds what the way to the other side carries, from what they say of
// the pictures that came. A picture that is too much for it takes the voice's
// place in every queue on the way: the voice gets late and full of holes.
type rateFit struct {
	mu        sync.Mutex
	bps       float64 // zero: whatever is wanted
	bad, good int     // reports in a row
	fair      int     // neither
	quickest  time.Duration
	fell      time.Time     // when less was last sent
	rest      time.Duration // how long to leave it at that
	tried     bool          // more was sent since
	lost      float64       // the worst since at
	at        time.Time
}

const (
	fitEvery = 800 * time.Millisecond // reports closer together count as one
	fitLate  = 300 * time.Millisecond // over the quickest answer: a queue is filling

	// Each time more turns out to be too much, the next try waits for twice as
	// long: a camera that grows and shrinks starts over each time, just when
	// the way is full.
	restLeast = 4 * time.Second
	restMost  = time.Minute
	fitForget = 10 * time.Second // without reports: nothing was sent, or it is another way
)

// report takes a share lost and how long an answer took (zero: unknown), and
// says how much to send, between least and most.
func (r *rateFit) report(lost float64, trip time.Duration, now time.Time, least, most int) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.bps == 0 || now.Sub(r.at) > fitForget {
		r.bps = max(r.bps, float64(most)/2) // the network may have been gone, and is just coming back
		if r.at.IsZero() {
			r.bps = float64(most)
		}
		r.bad, r.good, r.fair, r.quickest, r.lost, r.rest, r.tried = 0, 0, 0, 0, 0, 0, false
	}
	r.lost = max(r.lost, lost)
	if now.Sub(r.at) < fitEvery {
		return int(r.bps)
	}
	lost, r.lost, r.at = r.lost, 0, now
	late := time.Duration(0)
	if trip > 0 {
		if r.quickest == 0 || trip < r.quickest {
			r.quickest = trip
		} else {
			r.quickest += (trip - r.quickest) / 100 // another way may be longer for good
		}
		late = trip - r.quickest
	}
	more := 0.0
	switch {
	case lost > .1 || late > fitLate:
		r.good, r.fair = 0, 0
		if r.bad++; r.bad > 1 || lost > .3 {
			if r.tried {
				r.rest = min(2*r.rest, restMost)
			}
			// what came through is what there is room for
			r.bps = max(float64(least), r.bps*min(.85, 1-lost))
			r.bad, r.fell, r.tried = 0, now, false
			r.rest = max(r.rest, restLeast)
		}
	case lost < .03 && late < fitLate/2:
		r.bad, r.fair = 0, 0
		if r.good++; r.good > 3 {
			more = 1.15
		}
	case late >= fitLate/2: // a queue may be filling: no more for now
		r.good, r.fair, r.bad = 0, 0, 0
	default: // some ways always lose a little, whatever is sent
		r.good, r.bad = 0, 0
		if r.fair++; r.fair > 7 {
			more = 1.07
		}
	}
	if more > 0 && now.Sub(r.fell) >= r.rest && r.bps < float64(most) {
		r.good, r.fair, r.tried = 0, 0, true
		if r.bps = min(float64(most), r.bps*more); r.bps == float64(most) {
			r.rest, r.tried = 0, false // it carries all of it again
		}
	}
	return int(r.bps)
}

// tripOf is how long our report took to them and back, RFC 3550 6.4.1; zero
// when theirs doesn't tell.
func tripOf(r rtcp.ReceptionReport, now time.Time) time.Duration {
	if r.LastSenderReport == 0 {
		return 0
	}
	d := int32(ntp32(now) - r.LastSenderReport - r.Delay)
	if d < 0 {
		return 0
	}
	return time.Duration(d) * time.Second / 65536
}

// cameraArea is how large a picture bps is enough for. was is the area now: it
// grows again only with some to spare, since each change starts over.
func cameraArea(bps, was int) int {
	area := camPixels
	for _, s := range []struct{ bps, area int }{{700_000, 960 * 540}, {350_000, 640 * 360}} {
		need := s.bps
		if was <= s.area {
			need = need * 13 / 10
		}
		if bps < need {
			area = s.area
		}
	}
	return area
}

// forget starts over: the pictures go another way now.
func (r *rateFit) forget() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.at = time.Time{}
}
