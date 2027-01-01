package teams

import (
	"context"
	"maps"
	"testing"
)

// Who can't be added to a channel is known before anybody is: who is in it, and,
// in a private one, who isn't in its team. Teams is asked once for a while, and
// again after a change; without its answer nobody is ruled out.
func TestCantJoin(t *testing.T) {
	b, p, call, chans := privately(t, `,"memberRole":2`)
	const inOld, inTeam = "/v1/threads/19:old@thread.tacv2/members?", "/v1/threads/19:t@thread.tacv2/members?"
	people := func(oids ...string) string {
		out := `{"members":[{"id":"8:orgid:` + meOID + `"}`
		for _, o := range oids {
			out += `,{"id":"8:orgid:` + o + `"}`
		}
		return out + `]}`
	}
	p.set(inOld, people(anaOID))
	p.set(inTeam, people(anaOID))
	ask := func(ch string) map[string]string {
		return b.CantJoin(context.Background(), ch, []string{"UANA", "UBOB", "UNOBODY"})
	}
	want := map[string]string{"UANA": RefusedAlready, "UBOB": RefusedNotInTeam}
	for range 2 {
		if got := ask(chans["older"]); !maps.Equal(got, want) {
			t.Errorf("private: %v", got)
		}
	}
	if a, n := p.count(inOld), p.count(inTeam); a != 1 || n != 1 {
		t.Errorf("asked %d and %d times", a, n)
	}
	// an open channel is its whole team's: who isn't in it can be added
	open := slackID("C", "19:t@thread.tacv2")
	if got := ask(open); !maps.Equal(got, map[string]string{"UANA": RefusedAlready}) {
		t.Errorf("open: %v", got)
	}
	// somebody left: it is asked again
	p.set(inOld, people())
	call("conversations.kick", "channel", chans["older"], "user", "UANA")
	if got := ask(chans["older"]); !maps.Equal(got, map[string]string{"UBOB": RefusedNotInTeam}) {
		t.Errorf("after a change: %v", got)
	}
	// a team too big to read whole rules nobody out
	b.mu.Lock()
	r := b.rolls["19:t@thread.tacv2"]
	r.whole = false
	b.rolls["19:t@thread.tacv2"] = r
	b.mu.Unlock()
	if got := ask(chans["older"]); len(got) != 0 {
		t.Errorf("a list cut short: %v", got)
	}
	if got := ask("CNONE"); len(got) != 0 {
		t.Errorf("not a channel: %v", got)
	}
}
