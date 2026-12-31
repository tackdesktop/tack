package huddle

import (
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

// A picture is many packets, a whole one over a hundred. Sent all at once they
// fill what the router keeps: some are lost, the picture stands still until
// they come again, and the voice waits behind them. So they go one after the
// other, a little faster than the encoder makes them.

const (
	paceStep  = 5 * time.Millisecond
	paceHolds = 200 * time.Millisecond // no packet waits longer
	paceLeast = 1_000_000              // bits a second
	paceBurst = 2400                   // bytes that go at once: two packets
)

// videoTrack is a track for pictures that sends them so.
type videoTrack struct {
	*webrtc.TrackLocalStaticSample
	pace pacer
}

func newVideoTrack(fmtp, name, stream string) (*videoTrack, error) {
	t, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264, ClockRate: 90000, SDPFmtpLine: fmtp}, name, stream)
	if err != nil {
		return nil, err
	}
	return &videoTrack{TrackLocalStaticSample: t}, nil
}

func (t *videoTrack) Bind(c webrtc.TrackLocalContext) (webrtc.RTPCodecParameters, error) {
	return t.TrackLocalStaticSample.Bind(pacedContext{c, &t.pace})
}

type pacedContext struct {
	webrtc.TrackLocalContext
	p *pacer
}

func (c pacedContext) WriteStream() webrtc.TrackLocalWriter {
	return pacedWriter{c.TrackLocalContext.WriteStream(), c.p}
}

type pacedWriter struct {
	webrtc.TrackLocalWriter
	p *pacer
}

func (w pacedWriter) WriteRTP(h *rtp.Header, b []byte) (int, error) {
	return len(b), w.p.put(parcel{w.TrackLocalWriter, h.Clone(), slices.Clone(b)}, time.Now())
}

// parcel is a packet that waits for its turn.
type parcel struct {
	to webrtc.TrackLocalWriter
	h  rtp.Header
	b  []byte
}

type pacer struct {
	bps atomic.Int64 // what the encoder makes

	mu      sync.Mutex
	runs    bool
	line    []parcel
	waiting int       // their bytes
	least   int       // bytes a second that get the line away in time
	credit  int       // bytes that may go now
	at      time.Time // when that was counted
	err     error     // of what went last
	errTo   webrtc.TrackLocalWriter
}

func (p *pacer) put(x parcel, now time.Time) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.line) == 0 {
		p.earn(now)
		p.credit, p.least = min(p.credit, paceBurst), 0
	}
	p.line = append(p.line, x)
	p.waiting += len(x.b)
	p.least = max(p.least, p.waiting*int(time.Second/paceHolds))
	if !p.runs {
		p.runs = true
		go p.run()
	}
	if x.to != p.errTo {
		return nil
	}
	return p.err
}

// run sends the line, and ends when there is none.
func (p *pacer) run() {
	for {
		now, any := p.due(time.Now())
		if !any {
			return
		}
		for _, x := range now { // one that can't go says nothing of the next: it may be for another connection
			_, err := x.to.WriteRTP(&x.h, x.b)
			p.mu.Lock()
			p.err, p.errTo = err, x.to
			p.mu.Unlock()
		}
		time.Sleep(paceStep)
	}
}

// due takes what may go now. It reports false once nothing waits any more, and
// whoever sends is to end then.
func (p *pacer) due(now time.Time) (out []parcel, any bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.line) == 0 {
		p.runs = false
		return nil, false
	}
	p.earn(now)
	n := 0
	for ; n < len(p.line) && p.credit > 0; n++ {
		p.credit -= len(p.line[n].b)
		p.waiting -= len(p.line[n].b)
	}
	out = slices.Clone(p.line[:n])
	p.line = slices.Delete(p.line, 0, n)
	return out, true
}

// earn adds what may go since it was last counted (mu held).
func (p *pacer) earn(now time.Time) {
	rate := max(p.least, int(p.bps.Load())*5/2/8, paceLeast/8)
	since := min(now.Sub(p.at), time.Second)
	p.credit += int(int64(rate) * int64(since) / int64(time.Second))
	p.at = now
}
