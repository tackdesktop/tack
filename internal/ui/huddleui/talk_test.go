package huddleui

import (
	"slices"
	"testing"

	"github.com/some-du6e/clack/internal/huddle"
)

type talkHost struct {
	Host
	did []string
}

func (h *talkHost) Navigate(route string)         { h.did = append(h.did, "go "+route) }
func (h *talkHost) OpenThread(channel, ts string) { h.did = append(h.did, "thread "+channel+" "+ts) }
func (h *talkHost) RaiseMainWindow()              { h.did = append(h.did, "raise") }
func (h *talkHost) FocusComposer()                { h.did = append(h.did, "write") }

// Open thread always shows something: the huddle's thread, or the
// conversation it is in, in front and ready to write.
func TestOpenTalk(t *testing.T) {
	for _, c := range []struct {
		st   huddle.State
		want []string
	}{
		{huddle.State{Channel: "D1"}, []string{"go c/D1", "raise", "write"}},
		{huddle.State{Channel: "C1", ThreadTS: "1.2"}, []string{"thread C1 1.2", "raise"}},
		{huddle.State{Channel: "D1", ThreadChannel: "C2", ThreadTS: "1.2"}, []string{"thread C2 1.2", "raise"}},
	} {
		h := &talkHost{}
		if openTalk(h, c.st); !slices.Equal(h.did, c.want) {
			t.Errorf("%+v: %v, want %v", c.st, h.did, c.want)
		}
	}
}
