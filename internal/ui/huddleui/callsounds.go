package huddleui

import (
	"log"
	"sync"
	"time"

	"github.com/some-du6e/clack/internal/huddle"
)

// The sounds of who comes and goes, as in Slack's client (client-boot,
// playSoundOnYouJoin, playSoundOnUserJoin, playSoundOnUserLeft and
// playSoundOnYouLeft; read on 2026-12-29): one for you and another for anybody
// else, on the huddle's speakers, none with mute_huddle_sounds. The two that
// join share one throttle and the two that leave another, so getting into a
// huddle with people in it sounds once.
const (
	youJoinedSound  = "you_joined_call_v2-7029418.mp3"
	youLeftSound    = "you_left_call_v2-1bc1290.mp3"
	theyJoinedSound = "they_joined_call_v2-570b169.mp3"
	theyLeftSound   = "they_left_call_v2-95d3260.mp3"

	callSoundGap = 7 * time.Second
	// callSoundLong is how long they sound: the end of the huddle cuts one
	// that began less than this before.
	callSoundLong = 1200 * time.Millisecond
)

type callSounds struct {
	mu           sync.Mutex
	joined, left time.Time
	closed       bool // the app is closing
}

// due reports whether file sounds at now, and takes its turn. over is for the
// huddle's end.
func (c *callSounds) due(file string, over bool, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	last := &c.left
	if file == youJoinedSound || file == theyJoinedSound {
		last = &c.joined
	}
	since := now.Sub(*last)
	if c.closed || since < callSoundGap && !(over && since < callSoundLong) {
		return false
	}
	*last = now
	return true
}

// callSound plays file in s, or on its own when s is over (nil).
func (c *Controller) callSound(s *huddle.Session, file string) {
	app := c.h.Core()
	if app == nil || app.PrefBool("mute_huddle_sounds", false) || !c.sounds.due(file, s == nil, time.Now()) {
		return
	}
	if s == nil || PlayHook != nil {
		PlayCDNSound(file)
		return
	}
	if hush() {
		return
	}
	go func() {
		pcm, err := loadSound(file)
		if err != nil {
			log.Printf("sound %s: %v", file, err)
			return
		}
		s.PlaySound(file, pcm)
	}()
}

// readySounds has the sounds of the end at hand before it comes.
func readySounds() {
	if hush() || PlayHook != nil {
		return
	}
	go func() {
		for _, f := range []string{youLeftSound, theyLeftSound} {
			if _, err := loadSound(f); err != nil {
				log.Printf("sound %s: %v", f, err)
			}
		}
	}()
}
