package teams

import (
	"context"
	"time"

	"github.com/some-du6e/clack/internal/huddle"
)

// Somebody in a group's call or a meeting may mute another person. The call then
// drops their sound itself, whatever their microphone does, until they ask it not
// to: a microphone that is only on here is heard by nobody.

// silenced is what the call last said of the viewer's sound.
type silenced struct {
	on      bool
	known   bool // the call lists this device by its own name
	version int
	asked   time.Time // when the viewer turned their microphone on again
}

// staleMute is how long a list from before the viewer unmuted may still arrive.
// One that says the same later is the call's answer: they are muted still.
const staleMute = 5 * time.Second

// ownDevice reports whether what the call says is about this device, and not the
// viewer's phone: the one named as this one, or their only one in a call that
// never named it.
func (l *line) ownDevice(named bool, of int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.muted.known = l.muted.known || named
	return named || of == 1 && !l.muted.known
}

// ownMute takes what the call says of the viewer's sound.
func (l *line) ownMute(leg *huddle.Leg, muted bool, version int) {
	l.mu.Lock()
	m := &l.muted
	old := version > 0 && version < m.version || version <= m.version && muted && time.Since(m.asked) < staleMute
	news := !old && muted && !m.on
	if !old {
		m.on, m.version = muted, max(m.version, version)
	}
	l.mu.Unlock()
	if news {
		l.logf("alguém silenciou você")
		leg.Silenced()
	}
}

// unmuteWait is how long the microphone may look on with nobody hearing it.
const unmuteWait = 8 * time.Second

// unmute asks the call to let the viewer's sound through again. Where they may
// not, their microphone goes off again, as the others hear it, and it is false.
func (l *line) unmute() bool {
	l.mu.Lock()
	on, leg := l.muted.on, l.side
	if on {
		l.muted.on, l.muted.asked = false, time.Now()
	}
	l.mu.Unlock()
	if !on {
		return true
	}
	ctx, cancel := context.WithTimeout(l.b.ctx, unmuteWait)
	defer cancel()
	if err := l.post(ctx, "ligar o microfone", "POST", l.link("unmute"), obj{"from": l.from, "mediaTypes": []string{"audio"}}, nil); err != nil {
		l.mu.Lock()
		l.muted.on = true
		l.mu.Unlock()
		if leg != nil {
			leg.Silenced()
		}
		return false
	}
	return true
}
