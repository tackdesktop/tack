package messages

import (
	"slices"
	"testing"

	"github.com/some-du6e/clack/internal/core"
)

// The frame being drawn keeps the reactions it was made with while a click changes them.
func TestReactionLeavesTheFrameAlone(t *testing.T) {
	h := identityHost{}
	with := func(count int, self bool, users ...string) core.Reaction {
		return core.Reaction{Name: "grin", Count: count, Self: self, Users: users}
	}
	for name, c := range map[string]struct {
		has  []core.Reaction
		add  bool
		want []core.Reaction
	}{
		"one more":    {[]core.Reaction{with(1, false, "A")}, true, []core.Reaction{with(2, true, "A", "ME")}},
		"one less":    {[]core.Reaction{with(2, true, "A", "ME")}, false, []core.Reaction{with(1, false, "A", "ME")}},
		"the last":    {[]core.Reaction{with(1, true, "ME"), {Name: "tada", Count: 1}}, false, []core.Reaction{{Name: "tada", Count: 1}}},
		"another one": {[]core.Reaction{{Name: "tada", Count: 1}}, true, []core.Reaction{{Name: "tada", Count: 1}, with(1, true, "ME")}},
	} {
		t.Run(name, func(t *testing.T) {
			has := slices.Grow(slices.Clone(c.has), 4) // room for an append in place
			for i := range has {
				has[i].Users = slices.Grow(slices.Clone(has[i].Users), 4)
			}
			m := &model{msgs: []entry{{m: core.Message{TS: "1.1", Reactions: has}}}}
			s := &listState{m: m}
			var frame snap
			m.snapshot(&frame)
			s.mutateReaction(h, "1.1", "grin", c.add, "ME")
			same := func(a, b core.Reaction) bool {
				return a.Name == b.Name && a.Count == b.Count && a.Self == b.Self && slices.Equal(a.Users, b.Users)
			}
			if got := frame.msgs[0].m.Reactions; !slices.EqualFunc(got, c.has, same) {
				t.Errorf("the frame has %+v, and had %+v", got, c.has)
			}
			if got := m.msgs[0].m.Reactions; !slices.EqualFunc(got, c.want, same) {
				t.Errorf("there is %+v, want %+v", got, c.want)
			}
		})
	}
}
