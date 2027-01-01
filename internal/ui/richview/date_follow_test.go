package richview

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"gioui.org/op"

	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/store"
	"github.com/some-du6e/clack/internal/ui/uipref"
)

// A date that stays on the screen is laid out again once the day turns or the
// clock preferred is another, in a text and in a card.
func TestDatesFollow(t *testing.T) {
	old := *uipref.Get()
	t.Cleanup(func() { richtext.Now = time.Now; uipref.Set(old) })
	now := time.Date(2027, 1, 3, 10, 0, 0, 0, time.Local)
	richtext.Now = func() time.Time { return now }
	uipref.Set(store.Prefs{})
	at := strconv.FormatInt(time.Date(2027, 1, 4, 14, 5, 0, 0, time.Local).Unix(), 10)
	mrkdwn := `{"type":"section","text":{"type":"mrkdwn","text":"<!date^` + at + `^{date_long_pretty}, {time}|x>"}}`
	rich := `{"type":"date","timestamp":` + at + `,"format":"{date_long_pretty}, {time}"}`
	for name, blocks := range map[string]string{
		"a card": mrkdwn,
		"a text": `{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[` + rich + `]}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			now = time.Date(2027, 1, 3, 10, 0, 0, 0, time.Local)
			uipref.Set(store.Prefs{})
			st := newTestStyle()
			v := New(kitDoc(t, "["+blocks+"]"), Options{})
			shows := func(want string) {
				t.Helper()
				v.Layout(testGtx(new(op.Ops), 400), st, nil)
				if got := strings.TrimSpace(string(v.d.plain)); got != want {
					t.Errorf("%q, want %q", got, want)
				}
			}
			shows("Tomorrow, 2:05 PM")
			uipref.Set(store.Prefs{Time24: true})
			shows("Tomorrow, 14:05")
			now = now.Add(14*time.Hour + time.Second)
			shows("Today, 14:05")
			now = now.Add(24 * time.Hour)
			shows("Yesterday, 14:05")
		})
	}
}
