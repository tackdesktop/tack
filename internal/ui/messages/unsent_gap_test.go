package messages

import (
	"context"
	"fmt"
	"net/url"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
)

// A message that wasn't sent stays in its place however many come after it, and what is
// between it and the newest page is read as the list goes back: it isn't where the page starts.
func TestNothingMissingAfterAnUnsentOne(t *testing.T) {
	const ch = "C0FAKE00001"
	for name, read := range map[string]bool{"in a conversation never opened": false, "in one that was read": true} {
		t.Run(name, func(t *testing.T) {
			e := newFlingEnvHook(t, ch, 1, func(method string, _ url.Values) (any, bool) {
				if method == "chat.postMessage" {
					return map[string]any{"ok": false, "error": "cannot_post"}, true
				}
				return nil, false
			})
			ctx := context.Background()
			if read {
				if _, err := e.app.History(ctx, ch, ""); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := e.app.Send(ctx, core.SendOpts{Channel: ch, Text: "it doesn't go"}); err == nil {
				t.Fatal("it went")
			}
			var after []string
			for i := range 130 {
				ts, _ := e.fs.PostQuiet(ch, "", fmt.Sprint("after ", i))
				after = append(after, ts)
			}
			if read {
				if _, err := e.app.Refresh(ctx, ch); err != nil {
					t.Fatal(err)
				}
			}
			hb := hubFor(e.v.h)
			m := hb.channel(ch)
			hb.ensureLoaded(m)
			list := func(f func()) { m.mu.Lock(); defer m.mu.Unlock(); f() }
			for n := 0; n < 8; n++ {
				done := false
				until(t, 10*time.Second, "a page", func() {}, func() (ok bool) {
					list(func() { ok, done = m.loaded && !m.loading && !m.older, !m.hasMore })
					return ok
				})
				if done || !hb.loadOlder(m) {
					break
				}
			}
			list(func() {
				held, unsent := map[string]bool{}, 0
				for i := range m.msgs {
					if i > 0 && !tsLess(m.msgs[i-1].m.TS, m.msgs[i].m.TS) {
						t.Errorf("%s is after %s", m.msgs[i-1].m.TS, m.msgs[i].m.TS)
					}
					held[m.msgs[i].m.TS] = true
					if m.msgs[i].m.Failed {
						unsent++
						if i+1 == len(m.msgs) || m.msgs[i+1].m.TS != after[0] {
							t.Error("the first one after it isn't right after it")
						}
					}
				}
				missing := 0
				for _, ts := range after {
					if !held[ts] {
						missing++
					}
				}
				if missing > 0 || unsent != 1 || m.hasMore {
					t.Errorf("%d of %d are missing, with %d unsent, and there is more: %t", missing, len(after), unsent, m.hasMore)
				}
			})
		})
	}
}
