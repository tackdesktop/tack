package huddle

import (
	"context"
	"sync/atomic"
	"time"
)

// openVoiceDevice opens the microphone and the speakers as one device that
// takes what it plays out of what it hears: through a computer's own speakers
// the others would hear themselves. nil where the system has none. moved is
// called once when others would be opened (another default, or a picked one that
// went or came back): it stays on the ones it has.
var openVoiceDevice func(moved func()) (Device, error)

// watchAudio calls moved once when other devices would be opened than now, and
// opens none itself. nil where the system has no such thing.
var watchAudio func(mic, speakers string, moved func()) (stop func())

// watchPlain has the plain devices opened again then, also when none could be
// opened. A device that is both sides watches on its own.
func (s *Session) watchPlain() {
	if watchAudio == nil || s.o.OpenAudio != nil {
		return
	}
	ctx, stop := context.WithCancel(s.ctx)
	s.unwatch(stop)
	if s.voiced() { // opened as one meanwhile
		stop()
		return
	}
	_, speakers := SelectedAudioDevices()
	moved := make(chan struct{}, 1)
	end := watchAudio(MicInUse(), speakers, func() { moved <- struct{}{} })
	go func() {
		defer end()
		defer stop()
		select {
		case <-ctx.Done():
			return
		case <-moved:
		}
		time.Sleep(devicesSettle)
		if ctx.Err() == nil && s.canSwitch() {
			s.logf("huddle: the audio devices changed")
			s.SwitchAudio(true, true)
		}
	}()
}

// unwatch ends watchPlain, for next to take its place.
func (s *Session) unwatch(next func()) {
	s.mu.Lock()
	old := s.watching
	s.watching = next
	s.mu.Unlock()
	if old != nil {
		old()
	}
}

const devicesSettle = 400 * time.Millisecond // both sides of a headset, one after the other

// voiceAgain is when to try again after it didn't open: a headset that comes or
// goes takes the system a few seconds.
var voiceAgain = []time.Duration{2 * time.Second, 5 * time.Second, 15 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute}

// half is one of the two sides of a device that is both: it closes when both
// were given up.
type half struct {
	Device
	left *atomic.Int32
	gone atomic.Bool
}

func (h *half) Close() {
	if !h.gone.Swap(true) && h.left.Add(-1) == 0 {
		h.Device.Close()
	}
}

// voiced: this session's microphone and speakers are opened together.
func (s *Session) voiced() bool {
	return openVoiceDevice != nil && s.line != nil && s.o.OpenAudio == nil && !s.noVoice.Load()
}

// checkVoice looks into a voice device that gives nothing. In a quiet room, or
// while the other side talks, that is its job. But a microphone that hears the
// viewer while nothing of it comes out leaves them mute without knowing:
// better an echo than that. Another microphone is opened for it only when that
// is due (quietMic).
func (s *Session) checkVoice(why string, due bool) {
	if micAsleep() { // the lid was closed meanwhile
		s.openMic()
		return
	}
	if !s.voiced() {
		s.setMic(MicSilent, why)
		return
	}
	if !due {
		return
	}
	open := s.openAudio()
	if open == nil || !s.voiceMu.TryLock() {
		return
	}
	var peak atomic.Int64 // of the plain microphone, in millionths
	since := time.Now()
	d, err := open(s.logf)
	if err == nil {
		err = d.Start(func(pcm []int16) {
			if l := int64(level(pcm) * 1e6); l > peak.Load() {
				peak.Store(l)
			}
		}, nil)
		time.Sleep(1200 * time.Millisecond)
		d.Close()
	}
	s.voiceMu.Unlock()
	s.mic.mu.Lock()
	alive := s.mic.w.lastSound.After(since)
	s.mic.mu.Unlock()
	s.mu.Lock()
	theirs := s.stats.heardAt.After(since.Add(-time.Second))
	s.mu.Unlock()
	switch {
	case err != nil || alive || theirs:
	case peak.Load() == 0, peak.Load() > 8000: // not even noise, or somebody talking (-42 dB)
		// without it the microphone is judged on its own (checkMic)
		s.logf("huddle: the microphone hears %d dB and nothing comes out of the echo cancelling: going on without", decibels(float64(peak.Load())/1e6))
		s.voiceMute.Store(true)
		s.noVoice.Store(true)
		s.SwitchAudio(true, true)
	}
}

// openVoice opens both sides as one and makes them the session's. One at a
// time: the last one asked for is the one that stays.
func (s *Session) openVoice() bool {
	s.voiceMu.Lock()
	defer s.voiceMu.Unlock()
	d, err := openVoiceDevice(func() {
		time.Sleep(devicesSettle)
		if s.canSwitch() {
			s.logf("huddle: the audio devices changed")
			s.openMic()
		}
	})
	if err == nil {
		gen, mic := s.outReq.Add(1), s.micReq.Add(1)
		left := &atomic.Int32{}
		left.Store(2)
		if err = d.Start(s.hear(mic), s.pull(gen)); err == nil {
			if !s.installMic(&half{Device: d, left: left}, mic) {
				(&half{Device: d, left: left}).Close()
				return false
			}
			s.installSpeakers(&half{Device: d, left: left}, gen)
			s.apm.calm()
			s.noVoice.Store(false)
			s.unwatch(nil)
			s.logf("huddle: microphone and speakers with echo cancelling")
			return true
		}
		d.Close()
	}
	s.logf("%v (the others may hear themselves)", err)
	s.noVoice.Store(true)
	s.mu.Lock()
	_, old := s.dev.(*half)
	s.mu.Unlock()
	if old { // on devices that may be gone
		s.SwitchSpeakers(nil)
	}
	if !s.voiceTries.Swap(true) {
		go s.tryVoice()
	}
	return false
}

// tryVoice opens both sides as one again after they didn't. The plain ones go
// on meanwhile.
func (s *Session) tryVoice() {
	defer s.voiceTries.Store(false)
	for _, wait := range voiceAgain {
		select {
		case <-s.ctx.Done():
			return
		case <-time.After(wait):
		}
		if !s.canSwitch() || !s.noVoice.Load() || s.voiceMute.Load() || micAsleep() {
			return
		}
		if s.openVoice() {
			return
		}
	}
}
