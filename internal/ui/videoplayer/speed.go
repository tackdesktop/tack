package videoplayer

import (
	"image"
	"strconv"
	"time"

	"gioui.org/layout"

	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/richview"
)

// A video's playback speed (client-boot build of 2026-12: PlaybackSpeedButton Zc0V over
// MediaPlaybackSpeedControl upuT, VideoPlaybackSettingsButton, the keys of LtmB and
// VideoActionsButton's playback settings). It is one pref for everything that plays,
// media_playback_speed, so a voice message and a recorded meeting go at the same one.
//
//   - Over an inline player wider than 250px, the docked one too: "1x" at the end of the
//     controls row, opening the speeds.
//   - Narrower: a gear (Settings) whose menu has "Playback speed" with the one in force and
//     the speeds beside it, and Mute where the bar has no room for it (138px or less).
//   - In the media viewer: first in More actions, and the keys J or < for slower, L or >
//     for faster.

// SpeedMenu is a list of the speeds: what each says, the one in force, and what picks one.
type SpeedMenu struct {
	Labels   []string
	Selected int
	Pick     func(i int)
}

// Speeds are the speeds to choose from.
func (c *Controller) Speeds() SpeedMenu {
	c.mu.Lock()
	cur := c.prefSpeedLocked()
	c.mu.Unlock()
	m := SpeedMenu{Labels: make([]string, len(speeds)), Pick: func(i int) { c.setSpeed(speeds[i]) }}
	for i, v := range speeds {
		m.Labels[i] = speedLabel(v)
		if v == cur {
			m.Selected = i
		}
	}
	return m
}

// speedWait is how long a speed just picked holds while the pref, which changes once the
// server has it, is another. With a few picked in a row it goes through each of them.
const speedWait = 10 * time.Second

// setSpeed writes the pref, which every player's rate follows as it is laid out.
func (c *Controller) setSpeed(v float64) {
	c.mu.Lock()
	c.picks, c.speedAt = append(c.picks, v), time.Now()
	c.mu.Unlock()
	c.setPref("media_playback_speed", v)
	if c.env.Repaint != nil {
		c.env.Repaint()
	}
}

// StepSpeed is the viewer's keys: the next speed up or down, none past the ends.
func (c *Controller) StepSpeed(up bool) {
	m := c.Speeds()
	to := m.Selected - 1
	if up {
		to = m.Selected + 1
	}
	if to >= 0 && to < len(speeds) {
		m.Pick(to)
	}
}

// Speeds and StepSpeed are the controller's, for the media viewer.
func (v *Viewer) Speeds() SpeedMenu {
	if v == nil {
		return SpeedMenu{}
	}
	return v.c.Speeds()
}

func (v *Viewer) StepSpeed(up bool) {
	if v != nil {
		v.c.StepSpeed(up)
	}
}

// speedLabel is the speed control's "{speed}x".
func speedLabel(v float64) string {
	return i18n.T("stories_av", "{speed}x", "speed", strconv.FormatFloat(v, 'f', -1, 64))
}

// press is what the button z of a video's bar does: it opens the speeds, the gear's menu or
// the transcript, or turns the captions on or off. The bar stays while a menu is open.
func (r *Row) press(gtx layout.Context, t *tile, s richview.MediaSlot, z zone) {
	c := r.c
	c.mu.Lock()
	btn, mute := t.z.speed, t.z.mute.Empty()
	switch z {
	case zGear:
		btn = t.z.gear
	case zTranscript:
		btn = t.z.transcript
	}
	muted := c.muted
	c.mu.Unlock()
	view := btn.Add(s.At)
	at, win := view, image.Rectangle{}
	if full, _, ok := gtx.Source.AreaBounds(t); ok {
		win = btn.Add(full.Min.Sub(c.frameOrigin()))
		at = win
	}
	switch z {
	case zCaptions:
		c.captionsClick(s.File)
	case zTranscript:
		r.transcriptClick(s.File, win, view)
	default:
		r.menuAt(t, at, z == zGear, r.settingsItems(s.File, func() { r.transcriptClick(s.File, win, view) }), mute, muted)
	}
}

func (r *Row) menuAt(t *tile, at image.Rectangle, gear bool, items []SettingsItem, mute, muted bool) {
	c := r.c
	opened := func(on bool) {
		c.mu.Lock()
		t.menuOpen = on
		c.mu.Unlock()
		if !on && c.env.Repaint != nil {
			c.env.Repaint()
		}
	}
	closed := func() { opened(false) }
	switch {
	case gear && c.env.SettingsMenu != nil:
		opened(true)
		var flip func()
		if mute {
			flip = func() {
				c.mu.Lock()
				c.toggleMuteLocked()
				c.applyLocked(t)
				c.mu.Unlock()
			}
		}
		c.env.SettingsMenu(at, c.Speeds(), items, flip, muted, closed)
	case !gear && c.env.SpeedMenu != nil:
		opened(true)
		c.env.SpeedMenu(at, c.Speeds(), closed)
	}
}
