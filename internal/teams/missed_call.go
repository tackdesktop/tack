package teams

import (
	"context"
	"fmt"
	"log"
	"net/url"
	"strings"
	"time"
)

// A call that stopped ringing was missed, declined, or taken on another of
// the viewer's devices. Teams' call log knows which.

const callLogID = "48:calllogs"

type loggedCall struct {
	ID, Peer, Thread, State string
	In, Connected           bool
	Start                   time.Time
}

func callsIn(ms []rawMessage) []loggedCall {
	var out []loggedCall
	for _, m := range ms {
		var l struct {
			CallID, ThreadID, CallDirection, CallState, StartTime, ConnectTime, Originator string
			OriginatorParticipant                                                          struct{ ID string }
		}
		inner(m.Properties["call-log"], &l)
		start, err := time.Parse(time.RFC3339, l.StartTime)
		if err != nil {
			continue
		}
		answered, _ := time.Parse(time.RFC3339, l.ConnectTime)
		out = append(out, loggedCall{ID: l.CallID, Peer: or(l.OriginatorParticipant.ID, l.Originator), Thread: l.ThreadID, State: l.CallState,
			In: l.CallDirection == "incoming", Connected: answered.Year() > 1, Start: start})
	}
	return out
}

func (c loggedCall) missed() bool {
	return c.In && (c.State == "missed" || c.State == "" && !c.Connected)
}

// is reports whether c is the call in, which rang at about at. The two
// services don't always give a call the same id.
func (c loggedCall) is(in incoming, at time.Time) bool {
	if c.ID != "" && strings.EqualFold(c.ID, in.ID) {
		return true
	}
	d := c.Start.Sub(at)
	return c.In && d > -time.Minute && d < time.Minute && c.Peer == in.Caller
}

func (r *Remote) callLog(ctx context.Context) ([]loggedCall, error) {
	p, err := r.messages(ctx, r.chat+"/v1/users/ME/conversations/"+url.PathEscape(callLogID)+"/messages?view=msnp24Equivalent&pageSize=20")
	return callsIn(p.messages), err
}

var missedWaits = []time.Duration{2 * time.Second, 4 * time.Second, 10 * time.Second} // the log takes a moment

// rangOut tells the viewer of a call nobody took. at is when it rang.
func (b *Bridge) rangOut(ch string, in incoming, at time.Time) {
	if ch == "" || b.remote == nil {
		return
	}
	for _, d := range missedWaits {
		select {
		case <-b.ctx.Done():
			return
		case <-time.After(d):
		}
		calls, err := b.remote.callLog(b.ctx)
		if err != nil {
			log.Printf("teams: registro de chamadas: %v", err)
			continue
		}
		for _, c := range calls {
			if !c.is(in, at) {
				continue
			}
			if c.missed() {
				b.missedNotice(ch, in)
			}
			return
		}
	}
}

func (b *Bridge) missedNotice(ch string, in incoming) {
	log.Print("teams: chamada perdida")
	from, now := b.userID(in.Caller), time.Now()
	ts := fmt.Sprintf("%d.%06d", now.Unix(), now.Nanosecond()/1000)
	team := b.sess.World.Team()
	b.sess.World.Push(map[string]any{"type": "desktop_notification", "title": b.nameOf(from), "subtitle": "", "content": "Chamada perdida",
		"msg": ts, "ts": ts, "channel": ch, "user": from, "is_channel_invite": true, "launchUri": "slack://channel?id=" + ch + "&team=" + team})
}
