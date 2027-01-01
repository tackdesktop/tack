package popups

import (
	"net/url"
	"slices"
	"sync"
	"testing"

	"github.com/some-du6e/clack/internal/ui/theme"
)

// Outside Slack the Availability page has focus mode come with the calendar, and no automatic
// statuses, which are the service's; with no calendar, neither.
func TestFocusBlockOutsideSlack(t *testing.T) {
	h, fs := ccEnv(t)
	var mu sync.Mutex
	var set []string
	fs.SetHook(func(method string, f url.Values) (any, bool) {
		if method == "users.prefs.set" {
			mu.Lock()
			set = append(set, f.Get("name")+"="+f.Get("value"))
			mu.Unlock()
		}
		return nil, false
	})
	h.a.NotSlack = true
	pg := NewAvailabilityPage(h)
	o := avPageOverlay{pg}
	ccUntil(t, o, "the prefs", func() bool { return pg.p.loaded })
	var drew []string
	was := theme.DrawHook
	theme.DrawHook = func(s string) { drew = append(drew, s) }
	defer func() { theme.DrawHook = was }()
	frame := func() (statuses, block bool) {
		drew = nil
		ccFrame(o)
		return slices.Contains(drew, "Automatic statuses"), slices.Contains(drew, "Your calendar has a focus block")
	}
	if statuses, block := frame(); statuses || block {
		t.Errorf("with no calendar: statuses %v, focus block %v", statuses, block)
	}
	h.a.HasCalendar = true
	if statuses, block := frame(); statuses || !block {
		t.Errorf("with a calendar: statuses %v, focus block %v", statuses, block)
	}
	for _, want := range []bool{true, false} {
		pg.p.block.Click()
		ccUntil(t, o, "the preference", func() bool { return h.a.PrefBool(prefFocusCalendar, false) == want })
	}
	mu.Lock()
	defer mu.Unlock()
	if want := []string{"tack_focus_calendar=true", "tack_focus_calendar=false"}; !slices.Equal(set, want) {
		t.Errorf("wrote %q", set)
	}
}
