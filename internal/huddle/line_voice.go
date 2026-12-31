package huddle

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

// voiceTrack sends the microphone under the number the other side's last
// description gave Opus. pion keeps the first one it agreed on, and a number
// that has come to mean something else is decoded as that: static in their
// ear. Without a number for Opus nothing is sent at all.
type voiceTrack struct {
	logf   func(string, ...any)
	mu     sync.Mutex
	number uint8 // 0: none
	red    uint8 // for packets that have the ones before again; 0: they take none
	again  int   // how many of those go with each
	until  time.Time
	before []said
	out    webrtc.TrackLocalWriter
	ssrc   uint32
	seq    uint16
	ts     uint32
}

func (v *voiceTrack) Bind(c webrtc.TrackLocalContext) (webrtc.RTPCodecParameters, error) {
	for _, p := range c.CodecParameters() {
		if strings.EqualFold(p.MimeType, webrtc.MimeTypeOpus) {
			v.mu.Lock()
			defer v.mu.Unlock()
			v.out, v.ssrc = c.WriteStream(), uint32(c.SSRC())
			return p, nil
		}
	}
	return webrtc.RTPCodecParameters{}, webrtc.ErrUnsupportedCodec
}

func (v *voiceTrack) Unbind(webrtc.TrackLocalContext) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.out = nil
	return nil
}

func (v *voiceTrack) ID() string                { return "audio" }
func (v *voiceTrack) RID() string               { return "" }
func (v *voiceTrack) StreamID() string          { return "clack" }
func (v *voiceTrack) Kind() webrtc.RTPCodecType { return webrtc.RTPCodecTypeAudio }

var errNoVoice = errors.New("huddle: the other side has no number for Opus")

// send is one frame of the microphone.
func (v *voiceTrack) send(pkt []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.ts += frameSamples
	if v.out == nil || v.number == 0 {
		return errNoVoice
	}
	v.seq++
	number, body := v.number, pkt
	if v.red != 0 {
		if n := min(v.again, len(v.before)); n > 0 {
			number, body = v.red, withEarlier(v.number, v.before[len(v.before)-n:], v.ts, pkt)
		}
		v.before = append(v.before[max(0, len(v.before)-1):], said{v.ts, slices.Clone(pkt)})
	}
	_, err := v.out.WriteRTP(&rtp.Header{Version: 2, PayloadType: number, SequenceNumber: v.seq, Timestamp: v.ts, SSRC: v.ssrc}, body)
	return err
}

// agree takes the number out of the other side's description.
func (v *voiceTrack) agree(theirs string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	n := opusNumber(theirs)
	if n != v.number && v.logf != nil {
		v.logf("huddle: Opus is %d for them (0: none, we stay silent)", n)
	}
	if v.number, v.red = n, 0; n != 0 {
		v.red = soundNumber(theirs, "red/48000/2")
	}
}

func (v *voiceTrack) speaks(number uint8) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.number != 0 && v.number == number
}

// soundLines calls each with the lines of the description's first sound.
func soundLines(sdp string, each func(line string)) {
	in := false
	for line := range strings.SplitSeq(sdp, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, "m=") {
			if in {
				return
			}
			in = strings.HasPrefix(line, "m=audio ")
		}
		if in {
			each(line)
		}
	}
}

// opusNumber is the number sdp's sound has for Opus, 0 without one.
func opusNumber(sdp string) uint8 { return soundNumber(sdp, "opus/48000/2") }

func soundNumber(sdp, codec string) uint8 {
	offered, number := map[string]bool{}, uint8(0)
	soundLines(sdp, func(line string) {
		if rest, ok := strings.CutPrefix(line, "m=audio "); ok {
			if f := strings.Fields(rest); len(f) > 2 && f[0] != "0" {
				for _, n := range f[2:] {
					offered[n] = true
				}
			}
		}
		n, name, _ := strings.Cut(strings.TrimPrefix(line, "a=rtpmap:"), " ")
		if number == 0 && offered[n] && strings.HasPrefix(line, "a=rtpmap:") && strings.EqualFold(strings.TrimSpace(name), codec) {
			if v, err := strconv.ParseUint(n, 10, 7); err == nil {
				number = uint8(v)
			}
		}
	})
	return number
}

// onlyVoice leaves number, Opus, and red, if they take that, as the only
// formats of the sound in sdp, a description of ours: pion lists every number
// it ever agreed on, and the other side would take the first.
func onlyVoice(sdp string, number, red uint8) string {
	if number == 0 {
		return sdp
	}
	keep := []string{strconv.Itoa(int(number))}
	if red != 0 {
		keep = append(keep, strconv.Itoa(int(red)))
	}
	var b strings.Builder
	sound, done := false, false
	for line := range strings.SplitAfterSeq(sdp, "\n") {
		if strings.HasPrefix(line, "m=") {
			done = done || sound
			if sound = !done && strings.HasPrefix(line, "m=audio "); sound {
				if f := strings.Fields(line); len(f) > 3 {
					line = strings.Join(append(f[:3:3], keep...), " ") + "\r\n"
				}
			}
		}
		if sound {
			name, rest, _ := strings.Cut(line, ":")
			if n, _, _ := strings.Cut(rest, " "); (name == "a=rtpmap" || name == "a=fmtp" || name == "a=rtcp-fb") && !slices.Contains(keep, n) && n != "*" {
				continue
			} else if name == "a=fmtp" && red != 0 && n == keep[1] { // pion says there what it was at first
				line = "a=fmtp:" + n + " " + keep[0] + "/" + keep[0] + "\r\n"
			}
		}
		b.WriteString(line)
	}
	return b.String()
}

// hearReports reads what the other side says of the sound we send.
func (s *Session) hearReports(sender *webrtc.RTPSender, losing func(share float64, now time.Time)) {
	voice := uint32(0) // a report may tell of the picture too
	if e := sender.GetParameters().Encodings; len(e) > 0 {
		voice = uint32(e[0].SSRC)
	}
	for {
		pkts, _, err := sender.ReadRTCP()
		if err != nil {
			if closed(err) {
				return
			}
			continue
		}
		now := time.Now()
		for _, p := range pkts {
			var rs []rtcp.ReceptionReport
			switch p := p.(type) {
			case *rtcp.ReceiverReport:
				rs = p.Reports
			case *rtcp.SenderReport:
				rs = p.Reports
			}
			s.reported(voice, rs, now)
			for _, r := range rs {
				if r.SSRC == voice {
					losing(float64(r.FractionLost)/256, now)
				}
			}
		}
	}
}

func (s *Session) reported(voice uint32, rs []rtcp.ReceptionReport, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range rs {
		if r.SSRC != voice {
			continue
		}
		s.stats.theirLost = max(s.stats.theirLost, float64(r.FractionLost)/256)
		s.stats.theirJitter = max(s.stats.theirJitter, time.Duration(r.Jitter)*time.Second/sampleRate)
		if d := tripOf(r, now); d > 0 {
			s.stats.roundTrip = d
		}
	}
}

// ntp32 is the middle of an NTP time, as reports count.
func ntp32(t time.Time) uint32 {
	n := t.UnixNano()
	return uint32((n/1e9+2208988800)<<16) | uint32((n%1e9)<<16/1e9)
}
