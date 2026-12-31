package huddle

import (
	"errors"
	"os"
	"strconv"
	"time"

	"github.com/some-du6e/clack/internal/huddle/avperm"
)

// MicStatus is whether your microphone reaches the huddle. Anything but
// MicOK and MicStarting is a problem the UI shows (State.Mic, State.MicErr).
type MicStatus int

const (
	MicOK         MicStatus = iota
	MicStarting             // asking the OS for access, or opening the device
	MicDenied               // the OS said no (macOS System Settings › Privacy)
	MicRestricted           // blocked by policy (MDM, parental controls)
	MicNoUsage              // the app bundle can't ask (no usage description)
	MicFailed               // the device didn't open: MicErr says why
	MicSilent               // capture runs but delivers only zeros (or nothing)
	MicLid                  // the laptop's own, off while the lid is closed (lid.go)
)

func (m MicStatus) String() string {
	return [...]string{"ok", "starting", "denied", "restricted", "no usage description", "failed", "silent", "off for the closed lid"}[m]
}

// Problem reports whether m is something to tell the user about.
func (m MicStatus) Problem() bool { return m != MicOK && m != MicStarting }

// micSilentAfter is how long capture may deliver only exact zeros (or no
// callbacks at all) before the mic counts as silent. A real microphone's
// noise floor is never exactly zero for that long; macOS delivers zeros
// when TCC denies capture without telling the app.
const micSilentAfter = 2500 * time.Millisecond

func micFromPerm(st avperm.Status) MicStatus {
	switch st {
	case avperm.Authorized:
		return MicOK
	case avperm.Denied:
		return MicDenied
	case avperm.Restricted:
		return MicRestricted
	case avperm.NoUsageString:
		return MicNoUsage
	}
	return MicStarting
}

func (s *Session) setMic(m MicStatus, err string) {
	s.mu.Lock()
	changed := s.micStatus != m || s.micErr != err
	s.micStatus, s.micErr = m, err
	s.mu.Unlock()
	if changed {
		if m.Problem() {
			s.logf("huddle: microphone %s %s", m, err)
		}
		s.changed()
	}
}

// openDevice starts the speakers at once and the microphone in the
// background: on macOS it first waits for the OS's permission prompt.
func (s *Session) openDevice() {
	if dev := s.o.Device; dev != nil { // tests, the demo: one device, no prompt
		s.micStatus = MicOK
		if err := dev.Start(s.mic.write, s.play.pull); err != nil {
			s.micStatus, s.micErr = MicFailed, err.Error()
			s.logf("huddle: audio device: %v (no audio IO)", err)
			dev.Close()
			dev = newNullDevice()
			_ = dev.Start(nil, s.play.pull)
		}
		s.mic.started(time.Now())
		s.dev = dev
		return
	}
	if hz, _ := strconv.ParseFloat(os.Getenv("CLACK_HUDDLE_TONE"), 64); hz > 0 {
		dev := NewToneDevice(hz)
		_ = dev.Start(s.mic.write, s.play.pull)
		s.dev, s.micStatus = dev, MicOK
		return
	}
	gen := s.outReq.Add(1) // Join's: nothing else holds s yet
	s.outGen.Store(gen)
	s.dev = s.openSpeakers(gen)
	s.micStatus = MicStarting
	go s.openMic()
}

func (s *Session) openAudio() func(func(string, ...any)) (Device, error) {
	if s.o.OpenAudio != nil {
		return s.o.OpenAudio
	}
	return openDefaultDevice // nil without cgo
}

// openSpeakers opens the chosen output for open gen (outReq). It plays
// the huddle only while outGen is gen: from the swap that installs it
// (installSpeakers) until the next one.
func (s *Session) openSpeakers(gen uint64) Device {
	pull := s.pull(gen)
	if open := s.openAudio(); open != nil {
		d, err := open(s.logf)
		if err == nil {
			if err = d.Start(nil, pull); err == nil {
				return d
			}
			d.Close()
		}
		s.logf("huddle: speakers: %v (you won't hear the huddle)", err)
	}
	d := newNullDevice() // drains playback at real time
	_ = d.Start(nil, pull)
	return d
}

func (s *Session) pull(gen uint64) func([]int16) {
	return func(out []int16) {
		if s.outGen.Load() != gen {
			clear(out)
			return
		}
		s.play.pull(out)
	}
}

func (s *Session) micAccess() <-chan avperm.Status {
	if s.o.MicAccess != nil {
		return s.o.MicAccess()
	}
	return avperm.Request(avperm.Mic)
}

// openMic asks for access, then opens the default microphone. It runs on
// its own goroutine (the OS prompt can sit there for minutes).
func (s *Session) openMic() {
	s.setMic(MicStarting, "")
	var st avperm.Status
	select {
	case st = <-s.micAccess():
	case <-s.ctx.Done():
		return
	}
	if m := micFromPerm(st); m != MicOK {
		s.setMic(m, "")
		return
	}
	if asleep := s.o.OpenAudio == nil && standIn(s.logf); asleep {
		defer func() { // open all the same: it hears again as the lid opens
			s.mu.Lock()
			ok := s.micStatus == MicOK
			s.mu.Unlock()
			if ok {
				s.setMic(MicLid, "")
			}
		}()
	}
	if s.voiced() && s.openVoice() {
		return
	}
	if s.ctx.Err() != nil { // it ended meanwhile: the microphone's light must not come on again
		return
	}
	open := s.openAudio()
	if open == nil {
		s.setMic(MicFailed, "this build has no audio support")
		return
	}
	gen := s.micReq.Add(1)
	dev, err := open(s.logf)
	if err == nil {
		if err = dev.Start(s.hear(gen), nil); err != nil {
			dev.Close()
		}
	}
	if err == nil && dev == nil {
		err = errors.New("no microphone")
	}
	if err != nil {
		s.watchPlain()             // it may come back
		if s.micGen.Load() < gen { // else a later one is heard
			s.setMic(MicFailed, err.Error())
		}
		return
	}
	if s.installMic(dev, gen) {
		s.watchPlain()
	}
}

// hear takes what a microphone hears, for as long as it is the one in use.
func (s *Session) hear(gen uint64) func([]int16) {
	return func(pcm []int16) {
		if s.micGen.Load() == gen {
			s.mic.write(pcm)
		}
	}
}

// installMic makes dev the microphone and closes the one it replaces. One
// asked for later that is there already stays; one that failed doesn't count.
func (s *Session) installMic(dev Device, gen uint64) bool {
	s.mu.Lock()
	if s.ended || gen < s.micGen.Load() {
		s.mu.Unlock()
		dev.Close()
		return false
	}
	old := s.micDev
	s.micDev = dev
	s.micGen.Store(gen)
	s.selfAudio = false // a new microphone: detect its sound afresh
	s.quiet = quietMic{}
	s.mu.Unlock()
	if old != nil {
		old.Close()
	}
	s.mic.started(time.Now())
	s.setMic(MicOK, "")
	return true
}

// RetryMic asks for the microphone again (after the user changed System
// Settings, or plugged one in). It returns at once.
func (s *Session) RetryMic() {
	if s.o.Device != nil || os.Getenv("CLACK_HUDDLE_TONE") != "" {
		return
	}
	go s.openMic()
}

// checkMic flags a microphone that delivers only zeros, or nothing, and
// clears the flag once sound arrives. sendAudio calls it every frame.
func (s *Session) checkMic(now time.Time) {
	s.mu.Lock()
	cur, theirs := s.micStatus, now.Sub(s.stats.heardAt) < time.Second
	s.mu.Unlock()
	if cur != MicOK && cur != MicSilent && cur != MicLid {
		return
	}
	silent, why := s.mic.silent(now)
	if cur == MicOK && !silent && s.mic.heard() { // it works: when it stops it is looked into soon
		s.mu.Lock()
		s.quiet = quietMic{}
		s.mu.Unlock()
	}
	switch {
	case silent && cur == MicOK && (s.voiced() || lidClosed()):
		s.mic.started(now) // looked at again later
		s.mu.Lock()
		due := s.quiet.due(now, theirs)
		s.mu.Unlock()
		if due || lidClosed() {
			go s.checkVoice(why, due)
		}
	case silent && cur == MicOK:
		s.setMic(MicSilent, why)
	case !silent && cur != MicOK && s.mic.heard():
		s.setMic(MicOK, "")
	}
}

// quietMic is when a microphone that gives nothing is looked into (checkVoice).
// That opens another one, which can be heard in what plays: not while the other
// side talks, and less and less often in a room that is just quiet.
type quietMic struct {
	next time.Time
	wait time.Duration
}

func (q *quietMic) due(now time.Time, theirs bool) bool {
	if theirs || now.Before(q.next) {
		return false
	}
	q.wait = min(max(2*q.wait, micSilentAfter), 10*time.Second)
	q.next = now.Add(q.wait)
	return true
}

// micWatch is micFramer's health record. Callers hold micFramer.mu.
type micWatch struct {
	since     time.Time // capture started (zero = not watching)
	lastData  time.Time // last callback with samples
	lastSound time.Time // last callback with a non-zero sample
}

func (m *micFramer) started(now time.Time) {
	m.mu.Lock()
	m.w = micWatch{since: now}
	m.mu.Unlock()
}

func (m *micFramer) note(pcm []int16, now time.Time) {
	if m.w.since.IsZero() || len(pcm) == 0 {
		return
	}
	m.w.lastData = now
	for _, v := range pcm {
		if v != 0 {
			m.w.lastSound = now
			return
		}
	}
}

// heard reports a sample that wasn't zero since capture started.
func (m *micFramer) heard() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.w.lastSound.IsZero()
}

func (m *micFramer) silent(now time.Time) (bool, string) {
	m.mu.Lock()
	w := m.w
	m.mu.Unlock()
	if w.since.IsZero() || now.Sub(w.since) < micSilentAfter {
		return false, ""
	}
	if w.lastData.IsZero() || now.Sub(w.lastData) >= micSilentAfter {
		return true, "no audio from the microphone"
	}
	ref := w.lastSound
	if ref.IsZero() {
		ref = w.since
	}
	if now.Sub(ref) >= micSilentAfter {
		return true, "the microphone sends only silence"
	}
	return false, ""
}
