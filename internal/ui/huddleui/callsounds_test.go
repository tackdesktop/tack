package huddleui

import (
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/huddle"
)

// soundsHeard has the app's sounds written down in place of played.
func soundsHeard(t *testing.T) (take func() []string) {
	var mu sync.Mutex
	var heard []string
	PlayHook = func(f string) { mu.Lock(); heard = append(heard, f); mu.Unlock() }
	t.Cleanup(func() { PlayHook = nil })
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		h := heard
		heard = nil
		return h
	}
}

// later is what the throttle sees some seconds from now.
func later(c *Controller, d time.Duration) {
	c.sounds.mu.Lock()
	c.sounds.joined, c.sounds.left = c.sounds.joined.Add(-d), c.sounds.left.Add(-d)
	c.sounds.mu.Unlock()
}

// Slack's sounds: yours as you come and go, theirs as they do.
func TestCallSounds(t *testing.T) {
	installAVHooks(t)
	take := soundsHeard(t)
	e := newShotEnv(t, false)
	setPrefs(e.h.app, map[string]any{"huddles_play_music_when_last": false})
	me, ana, bob := huddle.Participant{UserID: huddle.FakeSelfUser, Self: true, InMedia: true}, huddle.Participant{UserID: "UANA", InMedia: true}, huddle.Participant{UserID: "UBOB", InMedia: true}
	state := func(phase huddle.Phase, ringing bool, who ...huddle.Participant) huddle.State {
		return huddle.State{Phase: phase, Ringing: ringing, Participants: append([]huddle.Participant{me}, who...)}
	}
	want := func(what string, files ...string) {
		t.Helper()
		if h := take(); !slices.Equal(h, files) {
			t.Errorf("%s: heard %v, want %v", what, h, files)
		}
	}

	s := avJoin(t, e)
	e.c.peersTick(s, state(huddle.Connecting, false))
	want("on the way")
	e.c.peersTick(s, state(huddle.Connecting, true))
	e.c.peersTick(s, state(huddle.Connecting, true))
	want("it rings", youJoinedSound)
	later(e.c, 10*time.Second)
	e.c.peersTick(s, state(huddle.Connected, false, ana))
	want("they answer", theyJoinedSound)
	e.c.peersTick(s, state(huddle.Connected, false, ana, bob))
	want("another right after")
	e.c.peersTick(s, state(huddle.Connected, false, ana))
	want("one leaves", theyLeftSound)
	later(e.c, 3*time.Second)
	e.c.ended(nil)
	want("the other leaves a little later")

	s = avJoin(t, e)
	later(e.c, 10*time.Second)
	e.c.peersTick(s, state(huddle.Connected, false, ana))
	e.c.peersTick(s, state(huddle.Connected, false, ana, bob))
	want("into one with people", youJoinedSound)
	e.c.peersTick(s, state(huddle.Connected, false))
	e.c.ended(nil)
	want("they hang up, which ends it at once", theyLeftSound, theyLeftSound)

	for _, c := range []struct {
		what string
		end  func(*huddle.Session)
		file string
	}{
		{"nobody answers", func(*huddle.Session) { e.c.ended(huddle.ErrNoAnswer) }, youLeftSound},
		{"it fails", func(*huddle.Session) { e.c.ended(errors.New("no")) }, youLeftSound},
		{"they hang up", func(*huddle.Session) { e.c.ended(nil) }, theyLeftSound},
		{"you leave", func(s *huddle.Session) { e.c.leave(s) }, youLeftSound},
	} {
		s = avJoin(t, e)
		later(e.c, 10*time.Second)
		c.end(s)
		want(c.what, c.file)
	}

	s = avJoin(t, e)
	later(e.c, 10*time.Second)
	e.c.peersTick(s, state(huddle.Connected, false, ana))
	take()
	e.c.mu.Lock()
	e.c.leaving = s
	e.c.mu.Unlock()
	e.c.peersTick(s, state(huddle.Connected, false))
	e.c.peersTick(s, state(huddle.Ended, false))
	want("on your way out")
	e.c.leave(s)
	want("you left", youLeftSound)

	setPrefs(e.h.app, map[string]any{"mute_huddle_sounds": true})
	s = avJoin(t, e)
	later(e.c, 10*time.Second)
	e.c.peersTick(s, state(huddle.Connected, false, ana))
	e.c.leave(s)
	want("muted")
	setPrefs(e.h.app, map[string]any{"mute_huddle_sounds": false})
	s = avJoin(t, e)
	later(e.c, 10*time.Second)
	e.c.Close()
	e.c.ended(nil)
	want("the app closes")
}
