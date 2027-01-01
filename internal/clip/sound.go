package clip

import "github.com/some-du6e/clack/internal/huddle"

// A video clip's sound: AAC where the system makes it, which every player and every
// service that takes a video knows, else Opus, which is what Slack's own recorder makes.

const videoSoundBps = 96000

// soundKind is how an encoder's packets are written down.
type soundKind struct {
	aac   bool
	frame int // samples in a packet
	lead  int // samples a player leaves out at the start
}

type soundEncoder interface {
	kind() soundKind
	// encode takes mono sound at Rate and hands over each packet as it is whole;
	// with end, what was left too.
	encode(pcm []int16, end bool, packet func([]byte)) error
	close()
}

// newAAC opens the system's AAC encoder; nil where there is none.
var newAAC func(bps int) (soundEncoder, error)

func newSoundEncoder() (soundEncoder, error) {
	if newAAC != nil {
		if e, err := newAAC(videoSoundBps); err == nil {
			return e, nil
		}
	}
	enc, err := huddle.NewOpusEncoder(1, videoSoundBps, true)
	if err != nil {
		return nil, err
	}
	return &opusSound{enc: enc, buf: make([]byte, opusMaxDataBytes)}, nil
}

type opusSound struct {
	enc  *huddle.OpusEncoder
	fifo []int16
	buf  []byte
}

// opusLead is libopus's lookahead at 48 kHz.
const opusLead = 312

func (e *opusSound) kind() soundKind { return soundKind{frame: FrameSamples, lead: opusLead} }

func (e *opusSound) encode(pcm []int16, end bool, packet func([]byte)) error {
	e.fifo = append(e.fifo, pcm...)
	if end && len(e.fifo)%FrameSamples != 0 {
		e.fifo = append(e.fifo, make([]int16, FrameSamples-len(e.fifo)%FrameSamples)...)
	}
	off := 0
	for ; len(e.fifo)-off >= FrameSamples; off += FrameSamples {
		pkt, err := e.enc.Encode(e.fifo[off:off+FrameSamples], FrameSamples, e.buf)
		if err != nil {
			return err
		}
		packet(append([]byte(nil), pkt...))
	}
	e.fifo = append(e.fifo[:0], e.fifo[off:]...)
	return nil
}

func (e *opusSound) close() { e.enc.Close() }
