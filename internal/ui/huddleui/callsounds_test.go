package huddleui

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/aloud"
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

// A reaction sounds, and is said, with Preferences > Accessibility: once each, as
// people react together, and not what was there before you came.
func TestReactionHeard(t *testing.T) {
	installAVHooks(t)
	take := soundsHeard(t)
	e := newShotEnv(t, false)
	setPrefs(e.h.app, map[string]any{"huddles_play_music_when_last": false})
	users := []string{huddle.FakeSelfUser, "UANA", "UBOB", "UCAT"}
	e.h.app.S.PutUsers([]slack.User{{ID: "UANA", RealName: "Ana"}, {ID: "UBOB", RealName: "Bob"}, {ID: "UCAT", RealName: "Cat"}})
	var said []string
	aloud.Voice = func(s string) { said = append(said, s) }
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false); aloud.Voice = nil })
	s := avJoin(t, e)
	at := time.Now()
	reacts := func(who ...string) {
		at = at.Add(time.Second)
		st := huddle.State{Phase: huddle.Connected}
		for _, id := range users {
			p := huddle.Participant{UserID: id, Self: id == huddle.FakeSelfUser, InMedia: true}
			if slices.Contains(who, id) {
				p.Reaction, p.ReactedAt = "tada", at
			}
			st.Participants = append(st.Participants, p)
		}
		e.c.peersTick(s, st)
		e.c.peersTick(s, st) // seen again, it is the same one
	}
	want := func(what string, sounds int, words string) {
		t.Helper()
		n := 0
		for _, f := range take() {
			if f == reactedSound {
				n++
			}
		}
		if got := strings.Join(said, "|"); n != sounds || got != words {
			t.Errorf("%s: %d sounds and %q, want %d and %q", what, n, got, sounds, words)
		}
		said = nil
	}
	me, ana, bob, cat := users[0], users[1], users[2], users[3]
	reacts(ana)
	want("both settings are off at first", 0, "")
	setPrefs(e.h.app, map[string]any{"huddles_reactions_play_sound": true, "huddles_reactions_read_out_loud": true})
	reacts(ana)
	want("one", 1, "Ana reacted with tada")
	reacts(me)
	want("you, right after", 0, "You reacted with tada")
	e.c.sounds.mu.Lock()
	e.c.sounds.reacted = e.c.sounds.reacted.Add(-6 * time.Second)
	e.c.sounds.mu.Unlock()
	reacts(ana, bob)
	want("two", 1, "Ana and Bob reacted with tada")
	reacts(me, bob)
	want("you and another", 0, "You and Bob reacted with tada")
	reacts(ana, bob, cat)
	want("many", 0, "Several people reacted with tada")
}
