package huddle

import (
	"slices"
	"strings"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

// voiceIn is the others' voice as it comes from the network, put in order. A
// packet that isn't there is waited for as long as there is something to play
// meanwhile: most come a moment later, by another way. One that doesn't come is
// taken out of the next, where Teams' own clients put it a second time, and
// only made up when it isn't there either.
type voiceIn struct {
	play  *playBuffer
	dec   *opusDec
	heard func(pcm []int16, pkt *rtp.Packet) // of one that came
	voice func(pcm []int16)                  // also of one that was found again
	bad   func(error)

	have bool
	next uint16 // the packet to play
	at   uint32 // where its sound begins, unless there was a pause
	held []waiting

	lost, saved int // what never came, and how much of it the next one had
}

type waiting struct {
	*rtp.Packet
	since time.Time
}

const (
	voiceLeft  = 15 * playMs            // with less to play a missing packet is given up
	voiceSpare = 5 * playMs             // or with less than this beside what the speakers take at a time
	voiceWaits = 150 * time.Millisecond // or after that long
	voiceLook  = 5 * time.Millisecond   // how often to look into it
	mostMadeUp = 5                      // frames in a row: more is no voice any more
)

// take takes a packet of the line as it comes. What isn't voice, like Teams'
// comfort noise, has its place among the numbers all the same: it is there, and
// nothing is played for it.
func (v *voiceIn) take(pkt *rtp.Packet, codec string, speech func(number uint8) bool, now time.Time) {
	switch {
	case strings.EqualFold(codec, mimeRed) && speech != nil:
		all := apart(pkt, speech)
		if n := len(all); n > 0 && all[n-1].SequenceNumber == pkt.SequenceNumber {
			pkt, all = all[n-1], all[:n-1]
		} else {
			pkt.Payload = nil
		}
		for _, p := range all {
			v.again(p, now)
		}
	case !strings.EqualFold(codec, webrtc.MimeTypeOpus) || speech != nil && !speech(pkt.PayloadType):
		pkt.Payload = nil
	}
	v.put(pkt, now)
}

// put takes a packet of the voice.
func (v *voiceIn) put(pkt *rtp.Packet, now time.Time) {
	ahead := int16(pkt.SequenceNumber - v.next)
	switch {
	case !v.have || ahead > 1000 || ahead < -1000: // another beginning
		v.have, v.next, v.at, v.held = true, pkt.SequenceNumber, pkt.Timestamp, nil
	case ahead < 0: // given up, or a second one of the same
		return
	}
	i, twice := slices.BinarySearchFunc(v.held, pkt.SequenceNumber, func(w waiting, n uint16) int { return int(int16(w.SequenceNumber - n)) })
	if !twice {
		v.held = slices.Insert(v.held, i, waiting{pkt, now})
	}
	v.tick(now)
}

// again takes a packet that came with a later one: only one that is missing.
func (v *voiceIn) again(pkt *rtp.Packet, now time.Time) {
	if ahead := int16(pkt.SequenceNumber - v.next); !v.have || ahead < 0 || slices.ContainsFunc(v.held, func(w waiting) bool { return w.SequenceNumber == pkt.SequenceNumber }) {
		return
	}
	v.lost, v.saved = v.lost+1, v.saved+1
	v.play.loses()
	v.put(pkt, now)
}

// tick plays what is due. It is to be called again within voiceLook while
// something is held.
func (v *voiceIn) tick(now time.Time) {
	for len(v.held) > 0 {
		first := v.held[0]
		if gap := int(first.SequenceNumber - v.next); gap > 0 {
			if left, step := v.play.ahead(); left > max(voiceLeft, step+voiceSpare) && now.Sub(first.since) < voiceWaits {
				return
			}
			v.fill(gap, first.Packet)
		}
		v.held = v.held[1:]
		v.next, v.at = first.SequenceNumber+1, first.Timestamp
		if len(first.Payload) == 0 {
			continue
		}
		pcm, err := v.dec.decode(first.Payload)
		if err != nil {
			v.bad(err)
			continue
		}
		v.at += uint32(len(pcm) / playChannels)
		v.play.push(pcm)
		v.voice(pcm)
		v.heard(pcm, first.Packet)
	}
}

// fill stands in for gap packets that didn't come before next.
func (v *voiceIn) fill(gap int, next *rtp.Packet) {
	v.lost += gap
	v.play.loses()
	frame := int(int32(next.Timestamp-v.at)) / gap
	if frame < sampleRate/400 || frame > 60*sampleRate/1000 || frame%(sampleRate/400) != 0 {
		frame = frameSamples
	}
	for i := max(0, gap-mostMadeUp); i < gap; i++ {
		again := i == gap-1 && len(next.Payload) > 0 && doubled(next.Payload)
		var from []byte
		if again {
			from = next.Payload
		}
		pcm, err := v.dec.missing(from, frame)
		if err != nil {
			v.bad(err)
			continue
		}
		if again {
			v.saved++
			v.voice(pcm)
		}
		v.play.push(pcm)
	}
}

// doubled reports whether an Opus packet has the sound of the one before it
// again (RFC 6716, 4.2.3 and 4.2.4): only speech has room for that.
func doubled(pkt []byte) bool {
	mode, stereo, frames := pkt[0]>>3, pkt[0]&4 != 0, 1
	if mode >= 16 || len(pkt) < 2 || pkt[0]&3 != 0 { // music, or several in one
		return false
	}
	if mode < 12 { // 10, 20, 40 or 60 ms, of 20 each
		frames = []int{1, 1, 2, 3}[mode&3]
	}
	flags := pkt[1] // an "is there speech" for each 20 ms, then whether it has the one before
	if flags<<frames&0x80 != 0 {
		return true
	}
	return stereo && flags<<(2*frames+1)&0x80 != 0
}
