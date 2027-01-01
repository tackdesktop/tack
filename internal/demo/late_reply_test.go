package demo

import (
	"testing"

	"github.com/some-du6e/clack/internal/slack"
)

// An answer that comes after a later one (the viewer's own is here at once) has its place in
// the thread, and the thread's last answer is still the later one: the client takes no news
// of a thread that says an older one.
func TestReplyAfterALaterOne(t *testing.T) {
	w, _ := condWorld(t)
	root := w.Receive("C1", slack.Message{TS: "1900000000.000000", User: "UANA", Text: "post"})
	for _, ts := range []string{"1900000001.000000", "1900000009.000000", "1900000005.000000"} {
		w.Receive("C1", slack.Message{TS: ts, User: "UBIA", Text: ts, ThreadTS: root})
	}
	var got []string
	for _, m := range w.ThreadOf("C1", root) {
		got = append(got, m.TS)
		if m.TS == root && (m.ReplyCount != 3 || m.LatestReply != "1900000009.000000") {
			t.Errorf("%d answers, the last one at %s", m.ReplyCount, m.LatestReply)
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if rs := w.replies["C1"][root]; len(got) != 4 || rs[1].TS != "1900000005.000000" || rs[2].TS != "1900000009.000000" {
		t.Errorf("the thread is %v", rs)
	}
}
