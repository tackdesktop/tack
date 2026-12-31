package huddle

import (
	"time"

	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
)

// pictures puts a video's packets in order and gives each picture as soon as
// its last packet is in. (pion's samplebuilder holds one until the next begins:
// what a shared screen showed last stayed unseen for as long as nothing moved.)
type pictures struct {
	ring    [pictureRing]*rtp.Packet
	came    [pictureRing]time.Time
	head    uint16 // the first not given yet
	last    uint16 // the newest
	started bool
	sure    bool // a picture begins at head
	cut     bool // some were given up without a word yet
	old     int  // packets from before head, in a row
	depack  codecs.H264Packet
}

const (
	pictureRing = 2048 // more than a second of a screen at its sharpest
	// pictureWait is how long a missing packet may take: it is asked for again
	// (NACK), twice if need be.
	pictureWait = 400 * time.Millisecond
)

func (b *pictures) push(p *rtp.Packet, now time.Time) {
	n := p.SequenceNumber
	if !b.started {
		b.started, b.head, b.last = true, n, n
	}
	switch ahead := int(int16(n - b.head)); {
	case ahead < 0: // one that came too late, or they started over
		most := 50
		if ahead > -pictureRing { // likely sent again, and once was enough
			most = 1000
		}
		if b.old++; b.old < most {
			return
		}
		fallthrough
	case ahead >= pictureRing:
		clear(b.ring[:])
		b.head, b.last, b.sure, b.cut = n, n, false, true
	}
	b.old = 0
	if b.at(n) != nil {
		return // twice
	}
	b.ring[n%pictureRing], b.came[n%pictureRing] = p, now
	if int16(n-b.last) > 0 {
		b.last = n
	}
}

// after is when it was clear that gap is missing: the packet after it came.
func (b *pictures) after(gap uint16) time.Time {
	for n := gap + 1; int16(b.last-n) >= 0; n++ {
		if b.at(n) != nil {
			return b.came[n%pictureRing]
		}
	}
	return time.Time{}
}

func (b *pictures) at(n uint16) *rtp.Packet { return b.ring[n%pictureRing] }

// pop gives the next picture, nil when none is whole yet. lost: something
// before it, or before what is to come, never came.
func (b *pictures) pop(now time.Time) (picture []byte, lost bool) {
	lost, b.cut = b.cut, false
	for b.started && int16(b.last-b.head) >= 0 {
		if p := b.at(b.head); p != nil && len(p.Payload) == 0 {
			b.drop(b.head + 1) // padding, which may go on for long
			continue
		}
		end, whole := b.end()
		switch {
		case whole:
			if !b.sure && !begins(b.at(b.head).Payload) { // the rest of one
				b.drop(end)
				b.sure = true
				continue
			}
			b.sure = true
			if picture = b.take(end); len(picture) > 0 {
				return picture, lost
			} // nothing but padding
		case int16(b.last-end) < 0: // still coming in
			return nil, lost
		case now.Sub(b.after(end)) < pictureWait && b.last-b.head < pictureRing*3/4:
			return nil, lost
		default:
			b.skip(end)
			lost = true
		}
	}
	return nil, lost
}

// waiting: something came that isn't a whole picture yet.
func (b *pictures) waiting() bool { return b.started && int16(b.last-b.head) >= 0 }

// open is the packet that should have come after the newest: the picture has not
// ended there. What nothing comes after is in no list of what is missing.
func (b *pictures) open() (next uint16, is bool) {
	if !b.waiting() {
		return 0, false
	}
	p := b.at(b.last)
	return b.last + 1, p != nil && len(p.Payload) > 0 && !p.Marker
}

// end finds where the picture at head ends (the packet after it), or the first
// one that is missing.
func (b *pictures) end() (end uint16, whole bool) {
	first := b.at(b.head)
	if first == nil {
		return b.head, false
	}
	for n := b.head; int16(b.last-n) >= 0; n++ {
		p := b.at(n)
		switch {
		case p == nil:
			return n, false
		case p.Timestamp != first.Timestamp:
			return n, true
		case p.Marker:
			return n + 1, true
		}
	}
	return b.last + 1, false
}

func (b *pictures) take(end uint16) (picture []byte) {
	for ; b.head != end; b.head++ {
		p := b.at(b.head)
		b.ring[b.head%pictureRing] = nil
		if len(p.Payload) == 0 {
			continue
		}
		if part, err := b.depack.Unmarshal(p.Payload); err == nil {
			picture = append(picture, part...)
		}
	}
	return picture
}

// skip gives up what is missing at gap, and goes on where a picture surely
// begins.
func (b *pictures) skip(gap uint16) {
	b.depack = codecs.H264Packet{} // half a fragment
	for n := gap + 1; int16(b.last-n) >= 0; n++ {
		p, before := b.at(n), b.at(n-1)
		if p != nil && (begins(p.Payload) || before != nil && (before.Marker || before.Timestamp != p.Timestamp)) {
			b.drop(n)
			return
		}
	}
	b.drop(b.last + 1)
	b.sure = false
}

func (b *pictures) drop(to uint16) {
	for ; b.head != to; b.head++ {
		b.ring[b.head%pictureRing] = nil
	}
}

// begins: a packet that can only be a picture's first, with the stream's
// parameters or the mark of a new one.
func begins(payload []byte) bool {
	const params, mark, several = 7, 9, 24
	if len(payload) == 0 {
		return false
	}
	kind := payload[0] & 31
	if kind == several && len(payload) > 3 {
		kind = payload[3] & 31
	}
	return kind == params || kind == mark
}
