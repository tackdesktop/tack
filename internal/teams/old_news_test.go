package teams

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/store"
)

// What was written while the computer slept, and what the viewer read on the phone before it
// got here, comes without a sound: it counts, as in Slack. What is new rings, in a thread of
// the viewer's too.
func TestOldNewsDoesNotRing(t *testing.T) {
	for name, c := range map[string]struct {
		age           time.Duration
		slept, answer bool
		read, left    bool
		rings         bool
	}{
		"now":                              {rings: true},
		"an answer, now":                   {answer: true, rings: true},
		"late, with no sleep":              {age: time.Hour, rings: true},
		"while it slept":                   {age: time.Hour, slept: true},
		"an answer, while it slept":        {age: time.Hour, slept: true, answer: true},
		"as it woke up":                    {age: time.Minute, slept: true, rings: true},
		"read on the phone":                {read: true},
		"read there, and left unread":      {read: true, left: true, rings: true},
		"an answer, with the channel read": {read: true, answer: true, rings: true},
		"while it slept, and left unread":  {age: time.Hour, slept: true, left: true, read: true},
	} {
		t.Run(name, func(t *testing.T) {
			b, p, _ := serveRemoteAs(t, true)
			w := &writtenTeams{calm: true}
			now := time.Now()
			id := func(ago time.Duration) int64 { return now.Add(-ago).UnixMilli() }
			k := &room{id: map[bool]string{true: "19:t@thread.tacv2", false: chatID}[c.answer], channel: c.answer}
			k.ch = b.byConv[k.id]
			k.said = []*chatLine{{id: id(3 * time.Hour), by: me, text: "minha", version: 1, reacts: map[string][]string{}}}
			w.rooms = []*room{k}
			p.mu.Lock()
			p.hook = w.answer
			p.mu.Unlock()
			cl, err := b.Session().NewClient()
			if err != nil {
				t.Fatal(err)
			}
			svc := core.New(cl, store.New(t.TempDir()))
			t.Cleanup(svc.Shutdown)
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			if err := svc.Boot(ctx); err != nil {
				t.Fatal(err)
			}
			svc.NotSlack = true
			svc.SetRealtime(true)
			evs, stop := svc.Subscribe()
			defer stop()
			eventually(t, "no socket", func() bool { return b.Session().FS.Sockets() > 0 })
			if _, err := svc.Refresh(ctx, k.ch); err != nil {
				t.Fatal(err)
			}
			if err := b.poll(ctx, false); err != nil {
				t.Fatal(err)
			}
			l := &chatLine{id: id(c.age), by: "8:orgid:ana", text: "nova", version: 1, reacts: map[string][]string{}}
			if c.answer {
				l.root = k.said[0].id
			}
			w.mu.Lock()
			k.said = append(k.said, l)
			at := strconv.FormatInt(now.UnixMilli(), 10)
			if c.read {
				k.read = at + ";" + at + ";0"
			}
			if c.left {
				k.mark = strconv.FormatInt(l.id-1, 10) + ";" + at + ";" + strconv.FormatInt(l.id, 10)
			}
			w.mu.Unlock()
			if c.slept {
				b.mu.Lock()
				b.polledAt = b.polledAt.Add(-2 * time.Hour)
				b.mu.Unlock()
			}
			if err := b.poll(ctx, false); err != nil {
				t.Fatal(err)
			}
			b.sess.World.Push(map[string]any{"type": "desktop_notification", "channel": k.ch, "ts": "the end"})
			ts, _ := slackTS(strconv.FormatInt(l.id, 10))
			came, rang := false, false
			for ended := false; !ended; {
				select {
				case ev := <-evs:
					var e struct {
						TS string `json:"ts"`
					}
					_ = json.Unmarshal(ev.Raw, &e)
					switch {
					case ev.Type == "message" && ev.TS == ts:
						came = true
						rang = rang || !c.answer && !ev.Msg.NoNotifications
					case ev.Type == "desktop_notification" && e.TS == ts:
						rang = true
					case ev.Type == "desktop_notification" && e.TS == "the end":
						ended = true
					}
				case <-ctx.Done():
					t.Fatal("nothing came")
				}
			}
			if !came || rang != c.rings {
				t.Errorf("it came: %v; it rang: %v, want %v", came, rang, c.rings)
			}
			if m, ok := b.sess.World.Message(k.ch, ts); !ok || m.NoNotifications {
				t.Errorf("kept as %+v", m)
			}
		})
	}
}
