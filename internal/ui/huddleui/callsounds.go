package huddleui

import (
	"log"
	"slices"
	"sync"
	"time"

	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/ui/aloud"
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

	// reactedSound is playSoundOnReaction's, a quarter as loud as it is.
	reactedSound = "bop_soft-d482391.mp3"

	callSoundGap    = 7 * time.Second
	reactedSoundGap = 5 * time.Second
	// callSoundLong is how long they sound: the end of the huddle cuts one
	// that began less than this before.
	callSoundLong = 1200 * time.Millisecond
)

type callSounds struct {
	mu                    sync.Mutex
	joined, left, reacted time.Time
	closed                bool // the app is closing
}

// due reports whether file sounds at now, and takes its turn. over is for the
// huddle's end.
func (c *callSounds) due(file string, over bool, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	last, gap := &c.left, callSoundGap
	switch file {
	case youJoinedSound, theyJoinedSound:
		last = &c.joined
	case reactedSound:
		last, gap = &c.reacted, reactedSoundGap
	}
	since := now.Sub(*last)
	if c.closed || since < gap && !(over && since < callSoundLong) {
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
		if file == reactedSound {
			pcm = slices.Clone(pcm) // the one that is kept stays as it is
			for i := range pcm {
				pcm[i] /= 4
			}
		}
		s.PlaySound(file, pcm)
	}()
}

// reactionsTick is what Slack does as people react, with Preferences >
// Accessibility: a sound (huddles_reactions_play_sound), and the screen reader says
// who it was (huddles_reactions_read_out_loud, BaseAnnounceHuddleReaction).
func (c *Controller) reactionsTick(s *huddle.Session, st huddle.State) {
	c.mu.Lock()
	t := &c.tick
	since := t.reacted
	var emoji []string
	who := map[string][]huddle.Participant{}
	for _, p := range st.Participants {
		if p.Reaction == "" || !p.ReactedAt.After(since) {
			continue
		}
		if who[p.Reaction] == nil {
			emoji = append(emoji, p.Reaction)
		}
		who[p.Reaction] = append(who[p.Reaction], p)
		if p.ReactedAt.After(t.reacted) {
			t.reacted = p.ReactedAt
		}
	}
	c.mu.Unlock()
	app := c.h.Core()
	if len(emoji) == 0 || app == nil {
		return
	}
	if app.PrefBool("huddles_reactions_play_sound", false) {
		c.callSound(s, reactedSound)
	}
	if !aloud.On() || !app.PrefBool("huddles_reactions_read_out_loud", false) {
		return
	}
	for _, e := range emoji {
		aloud.Announce(c.reactedWords(aloud.Emoji(e), who[e]))
	}
}

func (c *Controller) reactedWords(emoji string, who []huddle.Participant) string {
	if len(who) > 2 {
		return nsHuddles.T("Several people reacted with {emoji}", "emoji", emoji)
	}
	you := slices.IndexFunc(who, func(p huddle.Participant) bool { return p.Self })
	switch {
	case you >= 0 && len(who) == 1:
		return nsHuddles.T("You reacted with {emoji}", "emoji", emoji)
	case you >= 0:
		return nsHuddles.T("You and {name} reacted with {emoji}", "emoji", emoji, "name", c.displayName(who[1-you].UserID))
	case len(who) == 1:
		return nsHuddles.T("{name} reacted with {emoji}", "emoji", emoji, "name", c.displayName(who[0].UserID))
	}
	return nsHuddles.T("{name} and {otherName} reacted with {emoji}", "emoji", emoji, "name", c.displayName(who[0].UserID), "otherName", c.displayName(who[1].UserID))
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
