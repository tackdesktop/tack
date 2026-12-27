package popups

import (
	"image"
	"sync"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
)

// A service with more than active and away has all of it on the user menu;
// Slack's own menu stays as it is.
func TestUserMenuAvailability(t *testing.T) {
	h, _ := toolsEnv(t)
	find := func(keys ...string) (it MenuItem, ok bool) {
		items := NewUserMenu(h, image.Pt(40, 760)).items
		for _, k := range keys {
			if it, ok = toolsFind(items, k); !ok {
				return it, false
			}
			items = it.Sub
		}
		return it, ok
	}
	for _, k := range []string{"standing", "workplace", noItem} {
		if _, ok := find(k); ok {
			t.Errorf("Slack's menu has a row %q", k)
		}
	}

	now := core.Standing{Place: "remote"}
	var mu sync.Mutex // the choices are made off the UI goroutine
	locked := func(f func()) { mu.Lock(); defer mu.Unlock(); f() }
	h.a.Standing = func() (s core.Standing) { locked(func() { s = now }); return s }
	h.a.Stand = func(state string, until time.Time) error {
		locked(func() { now.State, now.Until = state, until })
		return nil
	}
	h.a.WorkFrom = func(place string) error { locked(func() { now.Place = place }); return nil }
	do := func(done func(core.Standing) bool, keys ...string) {
		t.Helper()
		it, ok := find(keys...)
		if !ok || it.Do == nil {
			t.Fatalf("no row %v", keys)
		}
		it.Do()
		for end := time.Now().Add(5 * time.Second); !done(h.a.Standing()); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%v did nothing: %+v", keys, h.a.Standing())
			}
		}
	}
	if it, _ := find("standing"); it.Right != "Automatic" || len(it.Sub) != 8 {
		t.Errorf("automatic: %q with %d rows", it.Right, len(it.Sub))
	}
	do(func(now core.Standing) bool { return now.State == "Busy" }, "standing", "standing-Busy")
	if it, _ := find("standing", "standing-Busy"); !it.Checked {
		t.Error("the chosen one isn't checked")
	}
	do(func(now core.Standing) bool { return time.Until(now.Until) > 50*time.Minute && now.State == "Busy" }, "standing", "standing-for", "standing-for-1 hour")
	do(func(now core.Standing) bool { return now.State == "" }, "standing", "standing-reset")
	do(func(now core.Standing) bool { return now.Place == "office" }, "workplace", "place-office")
	if it, _ := find("workplace"); it.Right != "Office" {
		t.Errorf("work location: %q", it.Right)
	}
}
