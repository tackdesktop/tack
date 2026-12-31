package huddle

import (
	"errors"
	"fmt"
	"math"
	"sync"
	"sync/atomic"
	"time"

	opus "github.com/kazzmir/opus-go/opus"
)

// Audio runs at Opus's native 48 kHz: the microphone is mono, the huddle's
// mixed audio from Chime is decoded and played as stereo.
const (
	sampleRate    = 48000
	frameSamples  = sampleRate / 50 // 20 ms
	playChannels  = 2
	maxPlayBuffer = sampleRate * playChannels / 2 // 500 ms

	playMs   = sampleRate * playChannels / 1000
	playGoal = 40 * playMs // what is kept ahead of the speakers
	lossGoal = 60 * playMs // and while packets are lost: what was in one comes with the next, 20 ms later
	lossFor  = 30 * sampleRate * playChannels
)

// quiet is a level below which nobody is saying anything, -50 dB.
const (
	quiet    = 0.0032
	lateFine = 60 * playMs  // more than this ahead all the time is delay for nothing
	lateBad  = 150 * playMs // and this isn't worth waiting for a silence
	fadeLen  = 5 * playMs
)

// Device is the sound card. Start begins delivering microphone PCM (mono,
// 48 kHz) to capture, in any chunk size, and pulls playback PCM (stereo
// interleaved, 48 kHz) from playback. Either side may be unavailable.
type Device interface {
	Start(capture func(pcm []int16), playback func(out []int16)) error
	Close()
}

// openDefaultDevice opens the system's default microphone and speakers
// (miniaudio when built with cgo; see audio_malgo.go).
var openDefaultDevice func(logf func(string, ...any)) (Device, error)

// toneDevice replaces the microphone with a synthetic tone (for testing on
// machines without a microphone) and discards playback.
type toneDevice struct {
	hz   float64
	stop chan struct{}
	once sync.Once
}

// NewToneDevice is a Device whose "microphone" is a hz sine tone that
// pulses on and off every second (so the speaking indicator moves). The
// playback side is pulled at real time and discarded.
func NewToneDevice(hz float64) Device { return &toneDevice{hz: hz, stop: make(chan struct{})} }

func (d *toneDevice) Start(capture func([]int16), playback func([]int16)) error {
	go func() {
		t := time.NewTicker(20 * time.Millisecond)
		defer t.Stop()
		mic := make([]int16, frameSamples)
		out := make([]int16, frameSamples*playChannels)
		var n int
		for {
			select {
			case <-d.stop:
				return
			case <-t.C:
			}
			for i := range mic {
				ph := float64(n) / sampleRate
				amp := 0.0
				if int(ph)%2 == 0 { // 1 s on, 1 s off
					amp = 0.25
				}
				mic[i] = int16(amp * 32767 * math.Sin(2*math.Pi*d.hz*ph))
				n++
			}
			if capture != nil {
				capture(mic)
			}
			if playback != nil {
				playback(out)
			}
		}
	}()
	return nil
}

func (d *toneDevice) Close() { d.once.Do(func() { close(d.stop) }) }

// nullDevice discards playback at real time and captures silence.
func newNullDevice() Device { return &toneDevice{hz: 0, stop: make(chan struct{})} }

// playBuffer is the jitter/FIFO between the network decoder and the sound
// card callback.
type playBuffer struct {
	mu     sync.Mutex
	buf    []int16
	muted  bool
	primed bool
	faint  bool // the last pull ran out: the next starts from nothing
	// low is the least there was ahead in the current window, over what this
	// one is known to have too much
	low, over int
	seen      int            // pulled in the window
	step      int            // pulled last
	room      int            // to be drawn out by
	lossy     int            // to be pulled until nothing was lost for a while
	tail      [fadeLen]int16 // what was played last
	// local is a sound mixed into your speakers only (the lounge music):
	// it never reaches the microphone or the huddle
	local     []int16
	localPos  int
	localLoop bool
	// sounds are the app's one-shot sounds on your speakers (Test
	// Speaker), each its own voice as each of Slack's sounds is its own
	// <audio> element (client-boot Ofe8: one cached element per URL), so
	// they play over the music and one played again starts over
	sounds map[string]*soundVoice
}

type soundVoice struct {
	pcm []int16
	pos int
}

func (p *playBuffer) push(pcm []int16) {
	p.mu.Lock()
	if n := len(pcm); p.over >= fadeLen*2 && n >= 4*fadeLen && (p.over > lateBad-playGoal || level(pcm) < quiet) {
		pcm = shorter(pcm, fadeLen*2)
		p.over -= n - len(pcm)
	}
	if !p.primed {
		p.room = 0 // it begins with that much
	} else if p.room > 0 && len(pcm) >= 4*fadeLen {
		n := len(pcm)
		pcm = longer(pcm, p.room)
		p.room -= len(pcm) - n
	}
	p.buf = append(p.buf, pcm...)
	if over := len(p.buf) - maxPlayBuffer; over > 0 {
		p.buf = append(p.buf[:0], p.buf[over:]...)
	}
	if len(p.buf) >= playGoal && p.lossy == 0 || len(p.buf) >= lossGoal {
		p.primed = true
	}
	p.mu.Unlock()
}

// shorter takes a part out of pcm's start, at most most of it: as much as makes
// the seam go over into what is most like it, whole waves of a voice.
func shorter(pcm []int16, most int) []int16 {
	const c = playChannels
	by := wave(most/c, func(by int) ([]int16, []int16) { return pcm[:fadeLen], pcm[by*c : by*c+fadeLen] })
	out := append([]int16(nil), pcm[by*c:]...)
	for i := range fadeLen {
		k := int32(i / c)
		out[i] = int16((int32(pcm[i])*(fadeLen/c-k) + int32(out[i])*k) / (fadeLen / c))
	}
	return out
}

// wave is by how many frames, up to most, two parts of a sound are apart that
// are most like each other.
func wave(most int, parts func(by int) (a, b []int16)) int {
	least := min(most, sampleRate/400) // of a high voice
	by, best := most, 0.0
	for n := least; n <= most; n++ {
		a, b := parts(n)
		var like, there float64
		for i := 0; i < len(a); i += 2 * playChannels {
			x, y := float64(a[i]), float64(b[i])
			like, there = like+x*y, there+y*y
		}
		if like > 0 {
			if v := like * like / there; v > best {
				by, best = n, v
			}
		}
	}
	return by
}

// longer has a part of pcm twice, at most most of it: as much as makes the seam
// go over into what is most like it, whole waves of a voice.
func longer(pcm []int16, most int) []int16 {
	const c = playChannels
	end := len(pcm) - fadeLen // the seam: what comes there goes over into what came by before
	by := c * wave(min(most, end-fadeLen)/c, func(by int) ([]int16, []int16) { return pcm[end:], pcm[end-by*c : end-by*c+fadeLen] })
	out := append(append(make([]int16, 0, len(pcm)+by), pcm...), pcm[len(pcm)-by:]...)
	for i := range fadeLen {
		k := int32(i / c)
		out[end+i] = int16((int32(pcm[end+i])*(fadeLen/c-k) + int32(pcm[end-by+i])*k) / (fadeLen / c))
	}
	return out
}

func fade(pcm []int16, in bool) {
	n := int32(len(pcm))
	for i := range pcm {
		k := int32(i)
		if !in {
			k = n - 1 - k
		}
		pcm[i] = int16(int32(pcm[i]) * k / max(1, n))
	}
}

// ahead is how much there is to play, none before it begins, and how much the
// speakers took last: some headsets take over twenty milliseconds at a time.
func (p *playBuffer) ahead() (left, step int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.primed {
		return 0, p.step
	}
	return len(p.buf), p.step
}

// loses says that packets are lost. What is played is drawn out a little then,
// so that there is time for what was in one to come with the next.
func (p *playBuffer) loses() {
	p.mu.Lock()
	if p.lossy == 0 {
		p.room = max(0, lossGoal-playGoal-len(p.buf)) // where there is that much left it is enough
	}
	p.lossy = lossFor
	p.mu.Unlock()
}

func (p *playBuffer) pull(out []int16) {
	p.mu.Lock()
	p.step, p.lossy = len(out), max(0, p.lossy-len(out))
	n := 0
	if p.primed {
		n = copy(out, p.buf)
		p.buf = append(p.buf[:0], p.buf[n:]...)
		if p.faint {
			fade(out[:min(n, fadeLen)], true)
			p.faint = false
		}
		copy(p.tail[:], p.tail[min(n, fadeLen):])
		copy(p.tail[max(0, fadeLen-n):], out[max(0, n-fadeLen):n])
		if n < len(out) { // nothing more: down from there, back the way it came, not off with a click
			p.primed, p.over, p.faint = false, 0, true
			end := out[n:min(n+fadeLen, len(out))]
			for i := range end {
				end[i] = p.tail[fadeLen-playChannels*(i/playChannels+1)+i%playChannels]
			}
			fade(end, false)
			n += len(end)
		}
		// after a stall in the network everything comes at once, and stays
		// late: what is there even at the lowest is delay and nothing else
		if p.seen == 0 || len(p.buf) < p.low {
			p.low = len(p.buf)
		}
		if p.seen += len(out); p.seen >= 2*sampleRate*playChannels {
			if p.seen, p.over = 0, 0; p.low > lateFine {
				p.over = p.low - playGoal
			}
		}
	}
	muted := p.muted
	if muted {
		n = 0
	}
	for i := n; i < len(out); i++ {
		out[i] = 0
	}
	// the local sound plays even deafened (Slack's lounge music is its own
	// audio element, not the huddle's)
	for i := 0; i < len(out) && len(p.local) > 0; i++ {
		if p.localPos >= len(p.local) {
			if !p.localLoop {
				p.local = nil
				break
			}
			p.localPos = 0
		}
		v := int32(out[i]) + int32(p.local[p.localPos])
		out[i] = int16(min(max(v, -32768), 32767))
		p.localPos++
	}
	for name, v := range p.sounds {
		n := min(len(out), len(v.pcm)-v.pos)
		for i := 0; i < n; i++ {
			s := int32(out[i]) + int32(v.pcm[v.pos+i])
			out[i] = int16(min(max(s, -32768), 32767))
		}
		if v.pos += n; v.pos >= len(v.pcm) {
			delete(p.sounds, name)
		}
	}
	p.mu.Unlock()
}

// playSound starts name's sound (interleaved stereo, 48 kHz) on your
// speakers from its start, whatever it was doing (Ofe8's ZH:
// currentTime = 0, then play), beside the other sounds; nil stops it.
func (p *playBuffer) playSound(name string, pcm []int16) {
	p.mu.Lock()
	if len(pcm) == 0 {
		delete(p.sounds, name)
	} else {
		if p.sounds == nil {
			p.sounds = map[string]*soundVoice{}
		}
		p.sounds[name] = &soundVoice{pcm: pcm}
	}
	p.mu.Unlock()
}

func (p *playBuffer) soundPlaying(name string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sounds[name] != nil
}

// playLocal mixes pcm (interleaved stereo, 48 kHz) into the speakers,
// replacing whatever local sound played; nil stops it.
func (p *playBuffer) playLocal(pcm []int16, loop bool) {
	p.mu.Lock()
	p.local, p.localPos, p.localLoop = pcm, 0, loop
	p.mu.Unlock()
}

func (p *playBuffer) localPlaying() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.local) > 0
}

func (p *playBuffer) setMuted(m bool) {
	p.mu.Lock()
	p.muted = m
	p.mu.Unlock()
}

// micFramer cuts captured PCM into 20 ms frames.
type micFramer struct {
	mu   sync.Mutex
	buf  []int16
	out  chan []int16
	drop int
	most int           // the most frames that waited, for the log
	at   time.Time     // the last write
	late time.Duration // the longest between two, for the log
	w    micWatch
}

// pauses is the longest the microphone kept the call waiting, the most frames
// that waited to be sent and those that were lost, since the last time asked.
func (m *micFramer) pauses() (late time.Duration, most, drop int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	late, most, drop = m.late, m.most, m.drop
	m.late, m.most, m.drop = 0, 0, 0
	return late, most, drop
}

// speakersDry counts the times the speakers wanted more than there was.
var speakersDry atomic.Int64

// micQueue holds over a second of the microphone: this side may be held up for
// that long, and what doesn't fit is a hole in a word.
const micQueue = 64

func newMicFramer() *micFramer { return &micFramer{out: make(chan []int16, micQueue)} }

func (m *micFramer) write(pcm []int16) {
	m.mu.Lock()
	now := time.Now()
	if !m.at.IsZero() {
		m.late = max(m.late, now.Sub(m.at))
	}
	m.at = now
	m.note(pcm, now)
	m.buf = append(m.buf, pcm...)
	for len(m.buf) >= frameSamples {
		f := make([]int16, frameSamples)
		copy(f, m.buf)
		m.buf = append(m.buf[:0], m.buf[frameSamples:]...)
		select {
		case m.out <- f:
		default:
			m.drop++
		}
		m.most = max(m.most, len(m.out))
	}
	m.mu.Unlock()
}

// level is the RMS of pcm on a 0..1 scale.
func level(pcm []int16) float64 {
	if len(pcm) == 0 {
		return 0
	}
	var s float64
	for _, v := range pcm {
		f := float64(v) / 32768
		s += f * f
	}
	return math.Sqrt(s / float64(len(pcm)))
}

// opusEnc and opusDec run every call into the transpiled libopus on the
// codec goroutine (codecstack.go): its C keeps Go stack addresses as
// uintptr, and on any other goroutine a stack that grows mid-call turns
// the frame into noise.

// voiceBps is what a voice gets, Teams' own maxaveragebitrate.
const voiceBps = 48000

type opusEnc struct{ e *opus.Encoder }

func newOpusEnc() (enc *opusEnc, err error) {
	codecCall(func() {
		var e *opus.Encoder
		if e, err = openEncoder(1, voiceBps); err != nil {
			return
		}
		_ = e.SetComplexity(5)
		enc = &opusEnc{e: e}
	})
	return enc, err
}

func (o *opusEnc) encode(pcm []int16, out []byte) (pkt []byte, err error) {
	// libopus's assertions abort (a Go panic in the transpiled build): drop
	// the frame and start a fresh encoder rather than take the app down
	defer func() {
		if r := recover(); r != nil {
			pkt, err = nil, fmt.Errorf("opus encoder: %v", r)
			if e, ferr := newOpusEnc(); ferr == nil {
				o.e = e.e // the old one may be mid-call state: leave it
			}
		}
	}()
	n, err := encodeOpus(o.e, pcm, frameSamples, out[:cap(out)])
	if err != nil {
		return nil, err
	}
	return out[:n], nil
}

type opusDec struct {
	d   *opus.Decoder
	pcm []int16
}

func newOpusDec() (dec *opusDec, err error) {
	codecCall(func() {
		var d *opus.Decoder
		if d, err = opus.NewDecoder(sampleRate, playChannels); err != nil {
			return
		}
		dec = &opusDec{d: d, pcm: make([]int16, 120*sampleRate/1000*playChannels)}
	})
	return dec, err
}

// decode returns interleaved stereo PCM (valid until the next call).
func (o *opusDec) decode(pkt []byte) (pcm []int16, err error) {
	return o.run(pkt, len(o.pcm)/playChannels, false)
}

// missing is the sound of frame samples of a packet that didn't come: from the
// one after it, or made up when that is nil.
func (o *opusDec) missing(next []byte, frame int) (pcm []int16, err error) {
	return o.run(next, frame, next != nil)
}

func (o *opusDec) run(pkt []byte, frame int, before bool) (pcm []int16, err error) {
	// a packet that trips libopus's assertions (a Go panic in the
	// transpiled build) is dropped, with a fresh decoder for the next one
	defer func() {
		if r := recover(); r != nil {
			opusAborts.Add(1)
			pcm, err = nil, fmt.Errorf("opus decoder: %v", r)
			if d, ferr := newOpusDec(); ferr == nil {
				o.d = d.d
			}
		}
	}()
	var n int
	codecCall(func() { n, err = o.d.Decode(pkt, o.pcm, frame, before) })
	if err != nil {
		return nil, err
	}
	return o.pcm[:n*playChannels], nil
}

// AudioDevice is one microphone or output (the join preview's and
// Preferences' device pickers).
type AudioDevice struct {
	ID, Name string
	Default  bool
}

// listAudioDevices lists capture (true) or playback devices; nil without
// cgo (audio_malgo.go).
var listAudioDevices func(capture bool) ([]AudioDevice, error)

// ErrNoAudio: this build has no sound card support.
var ErrNoAudio = errors.New("huddle: this build has no audio support")

// AudioDevices lists the microphones (capture) or outputs.
func AudioDevices(capture bool) ([]AudioDevice, error) {
	if listAudioDevices == nil {
		return nil, ErrNoAudio
	}
	return listAudioDevices(capture)
}

var devSel struct {
	sync.Mutex
	mic, speaker string
	stand        string // opened in place of mic (lid.go)
}

// OnSelectAudio, when set before any pick, runs after each one.
var OnSelectAudio func()

// SelectAudioDevices picks the microphone and output that sessions and
// previews open from now on (AudioDevice.ID; "" is the system default).
func SelectAudioDevices(mic, speaker string) {
	devSel.Lock()
	if devSel.mic != mic {
		devSel.stand = ""
	}
	devSel.mic, devSel.speaker = mic, speaker
	devSel.Unlock()
	if OnSelectAudio != nil {
		OnSelectAudio()
	}
}

// SelectedAudioDevices reports them.
func SelectedAudioDevices() (mic, speaker string) {
	devSel.Lock()
	defer devSel.Unlock()
	return devSel.mic, devSel.speaker
}
