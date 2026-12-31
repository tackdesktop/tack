package demo

import (
	"slices"
	"strings"

	"github.com/some-du6e/clack/internal/slack"
)

// Pin is a message at the top of a conversation. Message is it, when the
// conversation isn't loaded that far back.
type Pin struct {
	TS, By  string
	At      int64
	Message *slack.Message
}

// listsPins reports a conversation whose pins are a list of its own
// (SetPins), which its messages say nothing about.
func (w *World) listsPins(ch string) bool {
	return w.custom != nil && w.custom.Pins != nil && !strings.HasPrefix(ch, "C")
}

// SetPins makes ps ch's pins and pushes what changed.
func (w *World) SetPins(ch string, ps []Pin) {
	w.mu.Lock()
	old := w.pins[ch]
	now := make([]livePin, 0, len(ps))
	var evs []any
	tell := func(p livePin, on bool) {
		m := p.msg
		if x := w.msgPtrLocked(ch, p.TS); x != nil {
			if x.PinnedTo, x.PinnedInfo = nil, nil; on {
				x.PinnedTo, x.PinnedInfo = p.info(ch)
			}
			c := copyMsg(*x)
			m = &c
		}
		if m != nil {
			evs = append(evs, w.pinEventLocked(ch, p.By, *m, p.At, on))
		}
	}
	for _, p := range ps {
		l := livePin{TS: p.TS, By: p.By, At: p.At, msg: p.Message}
		i := slices.IndexFunc(old, func(o livePin) bool { return o.TS == p.TS })
		if i >= 0 {
			if l.By == "" { // the viewer's own, said without a name
				l.By = old[i].By
			}
			if l.msg == nil {
				l.msg = old[i].msg
			}
		}
		now = append(now, l)
		if i < 0 {
			tell(l, true)
		}
	}
	for _, o := range old {
		if !slices.ContainsFunc(now, func(p livePin) bool { return p.TS == o.TS }) {
			tell(o, false)
		}
	}
	w.pins[ch] = now
	w.pinsTabLocked(ch, len(old) > 0)
	w.mu.Unlock()
	w.pushAll(evs)
}

func (p livePin) info(ch string) ([]string, *slack.PinnedInfo) {
	return []string{ch}, &slack.PinnedInfo{Channel: ch, PinnedBy: p.By, PinnedTS: p.At}
}

// pinEventLocked is pin_added or pin_removed. w.mu is held.
func (w *World) pinEventLocked(ch, user string, m slack.Message, at int64, on bool) map[string]any {
	typ := "pin_removed"
	if on {
		typ = "pin_added"
	}
	return map[string]any{"type": typ, "user": user, "channel_id": ch, "event_ts": w.nextTSLocked(), "has_pins": on,
		"item": map[string]any{"type": "message", "channel": ch, "created": at, "created_by": user, "message": m}}
}
