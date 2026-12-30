package huddle

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
)

// cut makes the packets of n pictures from sequence number seq on. Every
// tenth is whole.
func cut(seq uint16, n int) (all [][]*rtp.Packet) {
	pay := &codecs.H264Payloader{}
	for i := range n {
		kind, size := byte(0x41), 1500+i*37%2500
		var au []byte
		if i%10 == 0 {
			au = append(au, 0, 0, 0, 1, 0x67, 1, 2, 3, 0, 0, 0, 1, 0x68, 4, 5)
			kind, size = 0x65, 5000
		}
		au = append(au, 0, 0, 0, 1, kind)
		au = append(au, bytes.Repeat([]byte{byte(i%200 + 5)}, size)...)
		var ps []*rtp.Packet
		for _, p := range pay.Payload(1100, au) {
			ps = append(ps, &rtp.Packet{Header: rtp.Header{Version: 2, SequenceNumber: seq, Timestamp: uint32(i) * 6000}, Payload: p})
			seq++
		}
		ps[len(ps)-1].Marker = true
		all = append(all, ps)
	}
	return all
}

// name tells which of cut's pictures it is, by the byte that fills it.
func name(picture []byte) int { return int(picture[len(picture)-1]) - 5 }

func TestPicturesAtOnce(t *testing.T) {
	b, now := &pictures{}, time.Now()
	for i, ps := range cut(65530, 40) { // over the end of the numbers
		for k, p := range ps {
			b.push(p, now)
			got, lost := b.pop(now)
			if whole := k == len(ps)-1; lost || (got != nil) != whole || whole && name(got) != i {
				t.Fatalf("picture %d, packet %d of %d: %d bytes, lost %v", i, k+1, len(ps), len(got), lost)
			}
		}
	}
}

func TestPicturesOutOfOrder(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 30 {
		var ps []*rtp.Packet
		for _, one := range cut(uint16(r.IntN(65536)), 60) {
			ps = append(ps, one...)
		}
		for i := 1; i < len(ps)-1; i++ { // the first is where it starts
			if j := i + r.IntN(4); j < len(ps) {
				ps[i], ps[j] = ps[j], ps[i]
			}
		}
		b, now, next := &pictures{}, time.Now(), 0
		for i, p := range ps {
			b.push(p, now)
			if i%7 == 0 { // twice
				b.push(p, now)
			}
			for {
				got, lost := b.pop(now)
				if lost {
					t.Fatal("lost, and all of it came")
				}
				if got == nil {
					break
				}
				if name(got) != next {
					t.Fatalf("picture %d instead of %d", name(got), next)
				}
				next++
			}
		}
		if next != 60 {
			t.Fatalf("%d of 60", next)
		}
	}
}

func TestPicturesLost(t *testing.T) {
	feed := func(b *pictures, at time.Time, ps ...*rtp.Packet) (s string) {
		for _, p := range ps {
			b.push(p, at)
			for {
				got, lost := b.pop(at)
				if lost {
					s += "lost "
				}
				if got == nil {
					break
				}
				s += fmt.Sprint(name(got), " ")
			}
		}
		return s
	}
	var flat []*rtp.Packet
	all := cut(100, 30)
	for _, ps := range all[4:] {
		flat = append(flat, ps...)
	}
	t0 := time.Now()
	start := func() *pictures {
		b := &pictures{}
		for i, ps := range all[:3] {
			if got := feed(b, t0, ps...); got != fmt.Sprint(i, " ") {
				t.Fatalf("picture %d: %q", i, got)
			}
		}
		return b
	}
	missing := all[3][0]
	b := start()
	if got := feed(b, t0.Add(100*time.Millisecond), append(append([]*rtp.Packet{}, all[3][1:]...), all[4]...)...); got != "" {
		t.Errorf("before the missing one came: %q", got)
	}
	if got := feed(b, t0.Add(200*time.Millisecond), missing); got != "3 4 " {
		t.Errorf("once it was sent again: %q", got)
	}
	b = start()
	if got := feed(b, t0, append(append([]*rtp.Packet{}, all[3][1:]...), all[4]...)...); got != "" {
		t.Errorf("before it is given up: %q", got)
	}
	if got := feed(b, t0.Add(500*time.Millisecond), all[5]...); got != "lost 4 5 " {
		t.Errorf("given up: %q", got)
	}
	if got := feed(b, t0.Add(500*time.Millisecond), missing); got != "" {
		t.Errorf("too late: %q", got)
	}

	// joined in the middle of a picture
	if got := feed(&pictures{}, t0, append(append([]*rtp.Packet{}, all[0][2:]...), all[1]...)...); got != "1 " {
		t.Errorf("from the middle on: %q", got)
	}
	// they start over with other numbers
	b = start()
	again := cut(60000, 60)
	got := ""
	for _, ps := range again {
		got += feed(b, t0, ps...)
	}
	if len(got) < 20 {
		t.Errorf("after other numbers: %q", got)
	}
	// nothing but padding, before and after
	b = start()
	pad := &rtp.Packet{Header: rtp.Header{SequenceNumber: all[3][0].SequenceNumber, Timestamp: all[2][0].Timestamp}}
	for _, p := range all[3] {
		p.SequenceNumber++
	}
	if got := feed(b, t0, append([]*rtp.Packet{pad}, all[3]...)...); got != "3 " {
		t.Errorf("padding: %q", got)
	}
}

// padding is what a sender fills its share of the way with: packets without
// anything in them, of the last picture's time.
func padding(from uint16, n int, ts uint32) (ps []*rtp.Packet) {
	for i := range n {
		ps = append(ps, &rtp.Packet{Header: rtp.Header{Version: 2, SequenceNumber: from + uint16(i), Timestamp: ts}})
	}
	return ps
}

func TestPicturesAmongPadding(t *testing.T) {
	done := make(chan string, 1)
	go func() {
		b, now, out := &pictures{}, time.Now(), ""
		all := cut(9, 3)
		seq := uint16(9)
		for _, ps := range all {
			for _, p := range ps {
				p.SequenceNumber = seq
				seq++
			}
			fill := padding(seq, 5000, ps[0].Timestamp)
			seq += 5000
			for _, p := range append(ps, fill...) {
				b.push(p, now)
				for {
					got, lost := b.pop(now)
					if lost {
						out += "lost "
					}
					if got == nil {
						break
					}
					out += fmt.Sprint(name(got), " ")
				}
			}
		}
		// a picture that never ends
		for i := range 5000 {
			b.push(&rtp.Packet{Header: rtp.Header{Version: 2, SequenceNumber: seq + uint16(i), Timestamp: 1 << 30}, Payload: []byte{0x41, 1}}, now)
			b.pop(now)
		}
		done <- out
	}()
	select {
	case got := <-done:
		if got != "0 1 2 " {
			t.Errorf("%q", got)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("it never ends")
	}
}

// Each missing packet has its own time to come.
func TestPicturesTwoMissing(t *testing.T) {
	b, t0 := &pictures{}, time.Now()
	ps := cut(1, 11)[10]
	if len(ps) < 5 {
		t.Fatal(len(ps))
	}
	at := func(ms int) time.Time { return t0.Add(time.Duration(ms) * time.Millisecond) }
	give := func(ms int, p *rtp.Packet) []byte {
		b.push(p, at(ms))
		got, lost := b.pop(at(ms))
		if lost {
			t.Fatalf("lost after %d ms", ms)
		}
		return got
	}
	give(0, ps[0])
	give(10, ps[2]) // 1 is missing
	give(300, ps[1])
	for _, p := range ps[4:] { // 3 is
		give(310, p)
	}
	give(600, ps[4])
	if got := give(650, ps[3]); got == nil {
		t.Error("all of it came, and it isn't given")
	}
}

// Numbers far ahead: what was between is lost, and that is said.
func TestPicturesJumpIsALoss(t *testing.T) {
	b, now, lost := &pictures{}, time.Now(), 0
	for _, all := range [][][]*rtp.Packet{cut(1, 5), cut(20000, 5)} {
		for _, ps := range all {
			for _, p := range ps {
				b.push(p, now)
				for {
					got, l := b.pop(now)
					if l {
						lost++
					}
					if got == nil {
						break
					}
				}
			}
		}
	}
	if lost != 1 {
		t.Errorf("lost %d times", lost)
	}
}

// Several holes one after the other are waited for at the same time: the
// picture must not fall behind the voice by all their waits.
func TestPicturesHolesWaitTogether(t *testing.T) {
	b, t0, all := &pictures{}, time.Now(), cut(1, 30)
	at := t0
	for i, ps := range all {
		at = t0.Add(time.Duration(i) * 66 * time.Millisecond)
		for k, p := range ps {
			if i > 0 && i%3 == 0 && k == 0 { // never comes
				continue
			}
			b.push(p, at)
		}
		for {
			got, _ := b.pop(at)
			if got == nil {
				break
			}
			if n := name(got); i-n > 7 {
				t.Fatalf("picture %d is given when %d came", n, i)
			}
		}
	}
	if behind := b.last - b.head; behind > 60 {
		t.Errorf("%d packets wait at the end", behind)
	}
}
