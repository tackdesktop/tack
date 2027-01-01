package demo

import (
	"encoding/json"
	"testing"
)

// What mentions the viewer counts also when it came before the app was opened, and what is
// left of it after they read a part.
func TestMentionsFromBefore(t *testing.T) {
	w, _ := condWorld(t)
	w.mu.Lock()
	h := w.hist["C1"]
	for i := range h {
		h[i].Text = "<@" + SelfID + "> oi"
	}
	n := len(h)
	newest, second, oldest := h[0].TS, h[1].TS, h[n-1].TS
	w.startTS = microTS(tsMicros(newest) + 1)
	w.lastRead["C1"] = microTS(tsMicros(oldest) - 1)
	w.seedRead["C1"], w.seedMent["C1"] = w.lastRead["C1"], 3
	w.mu.Unlock()
	count := func() (unread bool, mentions int) {
		t.Helper()
		b, _ := json.Marshal(w.counts())
		var c struct {
			Channels []struct {
				ID       string
				Unreads  bool `json:"has_unreads"`
				Mentions int  `json:"mention_count"`
			}
		}
		if err := json.Unmarshal(b, &c); err != nil {
			t.Fatal(err)
		}
		for _, x := range c.Channels {
			if x.ID == "C1" {
				return x.Unreads, x.Mentions
			}
		}
		t.Fatal("no C1")
		return
	}
	if u, m := count(); !u || m != n || n != 3 {
		t.Errorf("before reading: unread %v, %d of %d mentions", u, m, n)
	}
	w.MarkRead("C1", second)
	if u, m := count(); !u || m != 1 {
		t.Errorf("but one read: unread %v, %d mentions", u, m)
	}
	w.MarkRead("C1", newest)
	if u, m := count(); u || m != 0 {
		t.Errorf("all read: unread %v, %d mentions", u, m)
	}
}
