package huddleui

import (
	"reflect"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/huddle"
)

// Beside the huddle's window, the main one only has to draw when what it shows
// changes, not at every word.
func TestMainSees(t *testing.T) {
	now := time.Now()
	st := func(spoke time.Duration, vol float64) huddle.State {
		return huddle.State{Phase: huddle.Connected, Participants: []huddle.Participant{{UserID: "U1", Self: true}, {UserID: "U2", InMedia: true, Volume: vol, SpokeAt: now.Add(-spoke)}}}
	}
	same := func(a, b huddle.State) bool { return reflect.DeepEqual(mainSees(a, now), mainSees(b, now)) }
	one := st(100*time.Millisecond, .4)
	if !same(one, st(10*time.Millisecond, .9)) {
		t.Error("another word is a change")
	}
	if same(one, st(time.Second, 0)) {
		t.Error("they fell silent, and it is no change")
	}
	talk := st(100*time.Millisecond, .4)
	talk.Captions = []huddle.Caption{{}}
	if !same(one, talk) {
		t.Error("a caption is a change")
	}
	muted := st(100*time.Millisecond, .4)
	muted.Muted = true
	left := st(100*time.Millisecond, .4)
	left.Participants = left.Participants[:1]
	if same(one, muted) || same(one, left) {
		t.Error("muting or leaving is no change")
	}
	if one.Participants[1].Volume != .4 {
		t.Error("it changed the huddle's own list")
	}
}
