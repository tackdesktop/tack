package composer

import (
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/i18n"
)

func TestVisitText(t *testing.T) {
	now := time.Date(2027, 1, 30, 22, 15, 0, 0, time.Local)
	for _, c := range []struct {
		until time.Time
		want  string
	}{
		{now.Add(time.Hour + 44*time.Minute), "Your temporary membership expires at 11:59 PM. Want to stay?"},
		{now.Add(2 * time.Hour), "Your temporary membership expires tomorrow. Want to stay?"},
		{now.Add(25 * time.Hour), "Your temporary membership expires tomorrow. Want to stay?"},
		{now.Add(48 * time.Hour), "Your temporary membership expires in 2 days. Want to stay?"},
		{now.AddDate(0, 0, 7), "Your temporary membership expires in 7 days. Want to stay?"},
	} {
		if got := i18n.Plain(visitText(c.until, now, false)); got != c.want {
			t.Errorf("%v: %q, want %q", c.until.Sub(now), got, c.want)
		}
	}
}
