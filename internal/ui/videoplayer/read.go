package videoplayer

import (
	"fmt"
	"image"
	"math"
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/aloud"
	"github.com/some-du6e/clack/internal/ui/richview"
)

// The controls for a screen reader, with Slack's names. They are places in one area that
// takes the clicks, so each is told over it, and also while it isn't drawn: a video's are
// only under the pointer, and the reader has none.

// readControls is a video's.
func (r *Row) readControls(gtx layout.Context, t *tile) {
	if !aloud.On() {
		return
	}
	c := r.c
	c.mu.Lock()
	z, focus, playing := t.z, t.focus, t.playing
	elapsed, dur := t.elapsed, t.durLocked()
	volOpen := t.volOver || t.vol || t.volFocused()
	muted, vol, speed := c.muted, c.vol, c.prefSpeedLocked()
	c.mu.Unlock()
	mute := "Mute"
	if muted {
		mute, vol = "Unmute", 0
	}
	names := [fN]string{
		fPill:     playName(playing, dur),
		fMute:     i18n.T("stories_av", mute),
		fSpeed:    i18n.T("stories_av", "Playback speed") + ", " + speedLabel(speed),
		fCaptions: r.c.captionsTip(t.f), fTranscript: r.c.transcriptTip(t.f),
		fExpand: i18n.T("stories_av", "Expand"),
		fDock:   i18n.T("stories_av", "Dock to corner"),
		fMore:   i18n.T("stories_av", "More actions"),
	}
	if z.speed.Empty() {
		names[fSpeed] = i18n.T("stories_av", "Settings")
	}
	for i := range names {
		at := z.focusRect(i, volOpen)
		switch {
		case at.Empty():
		case i == fScrub && (z.vertical && volOpen || dur <= 0):
			// the volume is over it, or nothing says how long it is
		case i == fScrub:
			readSlider(gtx, at, i18n.T("stories_av", "Time scrubber"), SpokenTime(elapsed), share(elapsed, dur), focus == i)
		case i == fSlider:
			if !z.vertical { // a step is a click to one side
				readSlider(gtx, at, i18n.T("stories_av", "Volume"), fmt.Sprintf("%d%%", int(math.Round(vol*100))), vol, focus == i)
			}
		default:
			readPart(gtx, at, names[i], focus == i)
		}
	}
}

// readAudio is an audio player's.
func (r *Row) readAudio(gtx layout.Context, t *tile, s richview.MediaSlot) {
	if !aloud.On() {
		return
	}
	c := r.c
	c.mu.Lock()
	z, focus, playing := t.au.z, t.focus, t.playing && !t.loading
	elapsed, dur, speed := t.elapsed, t.durLocked(), c.prefSpeedLocked()
	c.mu.Unlock()
	if r.disabled(s.File) {
		o := op.Offset(z.play.Min).Push(gtx.Ops)
		aloud.Part(gtx.Ops, z.play.Size(), playName(false, dur))
		aloud.Unusable(gtx.Ops, z.play.Size(), true)
		o.Pop()
		return
	}
	for _, k := range audioControls {
		at, on := z.rect(k.zone), focus == k.tag
		if at.Empty() {
			continue
		}
		switch k.zone {
		case azPlay:
			readPart(gtx, at, playName(playing, dur), on)
		case azScrub:
			if dur > 0 {
				at.Min.X, at.Max.X = z.track.Min.X, z.track.Max.X // where a click is counted from
				readSlider(gtx, at, i18n.T("audio_player", "Time scrubber"), SpokenTime(elapsed), share(elapsed, dur), on)
			}
		case azTranscript:
			readPart(gtx, at, r.c.transcriptTip(s.File), on)
		case azSpeed:
			readPart(gtx, at, i18n.T("stories_av", "Playback speed")+", "+speedLabel(speed), on)
		case azMore:
			readPart(gtx, at, i18n.T("file", "More actions"), on)
		}
	}
}

func readPart(gtx layout.Context, at image.Rectangle, name string, focused bool) {
	defer op.Offset(at.Min).Push(gtx.Ops).Pop()
	aloud.Part(gtx.Ops, at.Size(), name)
	aloud.Reached(gtx.Ops, at.Size(), focused)
}

func readSlider(gtx layout.Context, at image.Rectangle, name, value string, along float64, focused bool) {
	defer op.Offset(at.Min).Push(gtx.Ops).Pop()
	aloud.Slider(gtx.Ops, at.Size(), name, value, along)
	aloud.Reached(gtx.Ops, at.Size(), focused)
}

// playName is the play button's name: what it does, and before it plays how long that is.
func playName(playing bool, dur time.Duration) string {
	if playing {
		return i18n.T("slack_kit_video", "Pause")
	}
	name := i18n.T("slack_kit_video", "Play")
	if dur > 0 {
		name += ", " + SpokenTime(dur)
	}
	return name
}

// share is how far into d is at.
func share(at, d time.Duration) float64 {
	if d <= 0 {
		return 0
	}
	return float64(at) / float64(d)
}

// SpokenTime is secondsToSpokenTime: a time in words.
func SpokenTime(d time.Duration) string {
	all := int(d / time.Second)
	h, m, s := all/3600, all%3600/60, all%60
	switch {
	case h > 0:
		return i18n.F("{hours} {hours, plural, =1 {hour} other {hours}}, {minutes} {minutes, plural, =1 {minute} other {minutes}}, {seconds} {seconds, plural, =1 {second} other {seconds}}", "hours", h, "minutes", m, "seconds", s)
	case m > 0:
		return i18n.F("{minutes} {minutes, plural, =1 {minute} other {minutes}}, {seconds} {seconds, plural, =1 {second} other {seconds}}", "minutes", m, "seconds", s)
	}
	return i18n.F("{seconds} {seconds, plural, =1 {second} other {seconds}}", "seconds", s)
}
