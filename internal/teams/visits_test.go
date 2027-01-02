package teams

import (
	"slices"
	"strconv"
	"testing"
	"time"
)

// A channel joined for a while goes when its time is over: Teams has nothing of the kind,
// so it is kept here, over a restart too, and ended once Teams takes it.
func TestVisits(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	w := b.Session().World
	hidden := slackID("C", "19:x@thread.tacv2")
	p.set("/v1/users/ME/conversations/19:x@thread.tacv2?view", `{"memberProperties":{},"properties":{}}`)
	p.set("PUT /v1/threads/19:x@thread.tacv2/members/", "null")
	p.set("PUT /v1/users/ME/conversations/19:x@thread.tacv2/properties", "null")
	now := time.Now()
	until := now.Add(time.Hour)
	join := func(at time.Time) {
		t.Helper()
		more := []string{"channel", hidden}
		if !at.IsZero() {
			more = append(more, "expiration_ts", strconv.FormatInt(at.Unix(), 10))
		}
		if r := call("conversations.join", more...); r["ok"] != true {
			t.Fatalf("join: %v", r)
		}
	}
	shown := func() bool {
		in, _ := names(call("search.modules.channels", "query", ""))
		return slices.Contains(in, "escondido")
	}
	if !w.NextVisitEnd().IsZero() {
		t.Error("something ends with nothing joined")
	}
	join(until)
	if got := w.NextVisitEnd(); got.Unix() != until.Unix() || !shown() {
		t.Errorf("it ends at %v, shown: %v", got, shown())
	}
	raw, err := w.State("")
	if err != nil || w.Restore(raw) != nil || w.NextVisitEnd().Unix() != until.Unix() {
		t.Errorf("after a restart it ends at %v (%v)", w.NextVisitEnd(), err)
	}
	if w.EndVisits(until.Add(-time.Minute)) || !shown() {
		t.Error("it went before its time")
	}

	p.mu.Lock()
	delete(p.answer, "PUT /v1/users/ME/conversations/19:x@thread.tacv2/properties") // Teams refuses
	p.mu.Unlock()
	if w.EndVisits(until.Add(time.Second)) || !shown() {
		t.Error("it went though Teams didn't let go of it")
	}
	p.set("PUT /v1/users/ME/conversations/19:x@thread.tacv2/properties", "null")
	if w.EndVisits(until.Add(2 * time.Second)) {
		t.Error("asked again at once")
	}
	if !w.EndVisits(until.Add(6*time.Minute)) || shown() || !w.NextVisitEnd().IsZero() {
		t.Errorf("after its time it is shown: %v, and ends at %v", shown(), w.NextVisitEnd())
	}

	// staying, and leaving before the time
	join(until)
	join(time.Time{})
	if !w.NextVisitEnd().IsZero() || w.EndVisits(until.Add(time.Hour)) || !shown() {
		t.Error("who stays is taken out")
	}
	call("conversations.leave", "channel", hidden)
	join(until)
	call("conversations.leave", "channel", hidden)
	if !w.NextVisitEnd().IsZero() {
		t.Error("the time of a channel left is kept")
	}
}
