package huddle

import (
	"slices"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

// A packet of the voice can have the ones before it again (RFC 2198, "red"):
// one that is lost on the way comes with the next then. Teams' clients take
// that and may send it. We do while they say that they lose some; our Opus
// has no room for a second time of its own, as theirs does.

const (
	mimeRed   = "audio/red"
	redNumber = 97 // as Teams' own clients have it, and they take no other

	losesSome = .02 // the share they lose from which one goes with each
	losesMany = .08 // and two: they are lost in a row then
	twiceFor  = 30 * time.Second
)

var redCodec = webrtc.RTPCodecParameters{RTPCodecCapability: webrtc.RTPCodecCapability{
	MimeType: mimeRed, ClockRate: sampleRate, Channels: 2, SDPFmtpLine: "111/111"}, PayloadType: redNumber}

// said is a packet that was sent.
type said struct {
	ts  uint32
	pkt []byte
}

// losing takes the share of our packets that they say they lost.
func (v *voiceTrack) losing(share float64, now time.Time) {
	want := 0
	switch {
	case share >= losesMany:
		want = 2
	case share >= losesSome:
		want = 1
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if want < v.again && now.Before(v.until) {
		return
	}
	if want != v.again && v.red != 0 && v.logf != nil {
		v.logf("huddle: they lose %.0f%% of our voice: each packet goes %d times", share*100, want+1)
	}
	if v.again = want; want > 0 {
		v.until = now.Add(twiceFor)
	}
}

// withEarlier is pkt behind the ones before it, oldest first.
func withEarlier(number uint8, before []said, ts uint32, pkt []byte) []byte {
	before = slices.DeleteFunc(slices.Clone(before), func(e said) bool { return ts-e.ts >= 1<<14 || len(e.pkt) >= 1<<10 })
	var b []byte
	for _, e := range before {
		back, n := ts-e.ts, len(e.pkt)
		b = append(b, 0x80|number, byte(back>>6), byte(back<<2)|byte(n>>8), byte(n))
	}
	b = append(b, number)
	for _, e := range before {
		b = append(b, e.pkt...)
	}
	return append(b, pkt...)
}

// apart is the packets in one of those, oldest first, as if each had come on
// its own. Nothing of one that is broken.
func apart(pkt *rtp.Packet, speech func(number uint8) bool) (all []*rtp.Packet) {
	type head struct {
		number uint8
		back   int
		size   int
	}
	var heads []head
	b := pkt.Payload
	for {
		if len(b) == 0 {
			return nil
		}
		if b[0]&0x80 == 0 {
			heads = append(heads, head{number: b[0]})
			b = b[1:]
			break
		}
		if len(b) < 4 {
			return nil
		}
		heads = append(heads, head{b[0] & 0x7f, int(b[1])<<6 | int(b[2])>>2, int(b[2]&3)<<8 | int(b[3])})
		b = b[4:]
	}
	for i, h := range heads {
		if i == len(heads)-1 {
			h.size = len(b)
		}
		if h.size > len(b) {
			return nil
		}
		one := b[:h.size:h.size]
		b = b[h.size:]
		n := voiceLength(one)
		if !speech(h.number) || n == 0 || h.back%n != 0 {
			continue
		}
		p := &rtp.Packet{Header: pkt.Header, Payload: one}
		p.PayloadType, p.SequenceNumber, p.Timestamp = h.number, pkt.SequenceNumber-uint16(h.back/n), pkt.Timestamp-uint32(h.back)
		all = append(all, p)
	}
	return all
}

// voiceLength is how many samples an Opus packet has, 0 when it is none (RFC
// 6716, 3.1).
func voiceLength(pkt []byte) int {
	if len(pkt) == 0 {
		return 0
	}
	const ms = sampleRate / 1000
	one, mode := 0, pkt[0]>>3
	switch {
	case mode < 12:
		one = []int{10 * ms, 20 * ms, 40 * ms, 60 * ms}[mode&3]
	case mode < 16:
		one = []int{10 * ms, 20 * ms}[mode&1]
	default:
		one = 5 * ms / 2 << (mode & 3)
	}
	switch pkt[0] & 3 {
	case 0:
	case 1, 2:
		one *= 2
	default:
		if len(pkt) < 2 {
			return 0
		}
		one *= int(pkt[1] & 0x3f)
	}
	if one > 120*ms {
		return 0
	}
	return one
}
