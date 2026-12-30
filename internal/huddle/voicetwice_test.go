package huddle

import (
	"bytes"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/pion/rtp"
)

// wire keeps what a voiceTrack sends.
type wire struct{ sent []*rtp.Packet }

func (w *wire) WriteRTP(h *rtp.Header, b []byte) (int, error) {
	w.sent = append(w.sent, &rtp.Packet{Header: *h, Payload: bytes.Clone(b)})
	return len(b), nil
}

func (w *wire) Write(b []byte) (int, error) { return len(b), nil }

const takesRed = "v=0\r\nm=audio 9 UDP/TLS/RTP/SAVPF 111 97\r\na=rtpmap:111 opus/48000/2\r\na=rtpmap:97 red/48000/2\r\na=fmtp:97 111/111\r\n"

func isOpus(n uint8) bool { return n == 111 }

func TestVoiceGoesTwice(t *testing.T) {
	w := &wire{}
	v := &voiceTrack{out: w, seq: 65533, ts: 1<<32 - 2*frameSamples}
	v.agree(takesRed)
	now := time.Now()
	say := func(n byte) *rtp.Packet {
		t.Helper()
		pkt := []byte{0xf8, n, n} // 20 ms
		if err := v.send(pkt); err != nil {
			t.Fatal(err)
		}
		pkt[1] = 0 // whoever sends has only one buffer
		return w.sent[len(w.sent)-1]
	}
	is := func(when string, p *rtp.Packet, want ...byte) {
		t.Helper()
		all := []*rtp.Packet{p}
		if len(want) > 1 {
			if p.PayloadType != 97 {
				t.Fatalf("%s: sent as %d", when, p.PayloadType)
			}
			all = apart(p, isOpus)
		}
		if len(all) != len(want) {
			t.Fatalf("%s: %d packets in it, not %d", when, len(all), len(want))
		}
		for i, one := range all {
			back := uint16(len(all) - 1 - i)
			if one.PayloadType != 111 || !bytes.Equal(one.Payload, []byte{0xf8, want[i], want[i]}) || one.SequenceNumber != p.SequenceNumber-back || one.Timestamp != p.Timestamp-uint32(back)*frameSamples {
				t.Errorf("%s: number %d is %v %v", when, i, one, one.Payload)
			}
		}
	}
	is("at first", say(1), 1)
	v.losing(.01, now)
	is("hardly any are lost", say(2), 2)
	v.losing(.03, now)
	is("some are lost", say(3), 2, 3)
	v.losing(.2, now)
	is("many are lost", say(4), 2, 3, 4)
	v.losing(0, now.Add(twiceFor/2))
	is("none for a moment", say(5), 3, 4, 5)
	v.losing(.03, now.Add(twiceFor+time.Second))
	is("some again", say(6), 5, 6)
	v.losing(0, now.Add(3*twiceFor))
	is("none any more", say(7), 7)
	v.losing(.2, now)
	v.agree("v=0\r\nm=audio 9 RTP/SAVP 111\r\na=rtpmap:111 opus/48000/2\r\n")
	is("they take none", say(8), 8)
}

func TestApart(t *testing.T) {
	pkt := func(b ...byte) *rtp.Packet {
		return &rtp.Packet{Header: rtp.Header{SequenceNumber: 5, Timestamp: 9600, PayloadType: 97}, Payload: b}
	}
	opus := []byte{0xf8, 1}
	with := func(head ...byte) *rtp.Packet { return pkt(append(append(head, opus...), opus...)...) }
	back := func(samples, size int) []byte {
		return []byte{0x80 | 111, byte(samples >> 6), byte(samples<<2) | byte(size>>8), byte(size)}
	}
	for name, c := range map[string]struct {
		p    *rtp.Packet
		seqs []uint16
	}{
		"one before":             {with(append(back(960, 2), 111)...), []uint16{4, 5}},
		"three before":           {with(append(back(2880, 2), 111)...), []uint16{2, 5}},
		"alone":                  {pkt(111, 0xf8, 1), []uint16{5}},
		"not a whole one before": {with(append(back(500, 2), 111)...), []uint16{5}},
		"something else before":  {with(0x80|13, 960>>6, 0, 2, 111), []uint16{5}},
		"nothing":                {pkt(), nil},
		"no last one":            {pkt(back(960, 2)...), nil},
		"cut off":                {pkt(0x80|111, 15), nil},
		"longer than there is":   {pkt(append(append(back(960, 900), 111), opus...)...), nil},
		"an empty last one":      {pkt(append(append(back(960, 2), 111), opus...)...), []uint16{4}},
	} {
		var seqs []uint16
		for _, p := range apart(c.p, isOpus) {
			seqs = append(seqs, p.SequenceNumber)
		}
		if len(seqs) != len(c.seqs) || len(seqs) > 0 && seqs[0] != c.seqs[0] {
			t.Errorf("%s: %v, not %v", name, seqs, c.seqs)
		}
	}
	r := rand.New(rand.NewPCG(1, 2))
	for range 20000 { // whatever comes
		b := make([]byte, r.IntN(24))
		for i := range b {
			b[i] = byte(r.Uint32())
			if r.IntN(3) == 0 {
				b[i] = 0x80 | 111
			}
		}
		apart(pkt(b...), isOpus)
		doubled(append([]byte{byte(r.Uint32())}, b...))
	}
}

func TestVoiceLength(t *testing.T) {
	for toc, want := range map[byte]int{0 << 3: 480, 1 << 3: 960, 3 << 3: 2880, 12 << 3: 480, 15 << 3: 960, 16 << 3: 120, 19 << 3: 960, 31 << 3: 960, 31<<3 | 1: 1920, 31<<3 | 2: 1920, 31<<3 | 3: 2880} {
		if n := voiceLength([]byte{toc, 3}); n != want {
			t.Errorf("%#x is %d samples, not %d", toc, n, want)
		}
	}
	if voiceLength(nil) != 0 || voiceLength([]byte{31<<3 | 3}) != 0 || voiceLength([]byte{3<<3 | 3, 9}) != 0 {
		t.Error("something that is no packet has a length")
	}
	for _, p := range voicePackets(t) {
		if voiceLength(p) != frameSamples {
			t.Fatal("a packet of the made-up voice isn't 20 ms")
		}
	}
}

// A minute of talk of which one packet in twenty is lost, and one in ten: what
// goes twice, and three times, is all there but where as many are lost in a
// row.
func TestVoiceTwiceOverNetworks(t *testing.T) {
	for _, c := range []struct {
		name  string
		share float64
		most  int // of 3000
	}{{"loses 5%", .05, 14}, {"loses 5%", .1, 2}} {
		w := &wire{}
		out := &voiceTrack{out: w}
		out.agree(takesRed)
		out.losing(c.share, time.Now())
		v, p := newVoiceIn(t)
		voice, first := voicePackets(t), uint16(0)
		took := func(pkt *rtp.Packet, now time.Time) { // as if ours had sent it
			if first == 0 {
				first = pkt.SequenceNumber
			}
			for n := len(w.sent); n <= int(pkt.SequenceNumber-first); n++ { // the ones that were lost, too
				_ = out.send(voice[(int(first)-65000+n)%len(voice)])
			}
			s := *w.sent[pkt.SequenceNumber-first]
			s.SequenceNumber, s.Timestamp = pkt.SequenceNumber, pkt.Timestamp
			if s.PayloadType == 111 {
				v.put(&s, now)
				return
			}
			for _, one := range apart(&s, isOpus) {
				if one.SequenceNumber != s.SequenceNumber {
					v.again(one, now)
				} else {
					v.put(one, now)
				}
			}
		}
		h := overNetwork(t, c.name, p, took, v.tick)
		t.Logf("%d times: dry %d ms, lost %d, made up %d; %v ahead", out.again+1, h.dry, v.lost, v.lost-v.saved, h.delay)
		if n := v.lost - v.saved; n > c.most || v.saved < 100 {
			t.Errorf("%d made up, %d found again", n, v.saved)
		}
	}
}
