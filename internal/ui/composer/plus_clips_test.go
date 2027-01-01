package composer

import (
	"image"
	"strings"
	"testing"

	"github.com/some-du6e/clack/internal/store"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// The + menu has the two clips where there is a recorder for them: after the snippet, as
// Slack's.
func TestPlusMenuClips(t *testing.T) {
	app, _ := syntheticApp(t, func(*store.Store) {})
	a := newAttachments(&ovHost{slickHost: &slickHost{app: app, th: theme.New(false)}})
	ran := ""
	items := a.plusMenuItems(plusMenu{ch: tChGen, snippet: func() {}, anchor: image.Rect(1, 2, 3, 4),
		video: func() { ran += "video " },
		audio: func(at image.Rectangle) { ran += "audio " + at.String() }})
	var labels []string
	for _, it := range items {
		labels = append(labels, it.Label)
		if strings.Contains(it.Label, "clip") {
			it.Do()
		}
	}
	if got := strings.Join(labels, ", "); got != "Text snippet, Record video clip, Record audio clip, Upload from your computer" {
		t.Errorf("the rows are %s", got)
	}
	if ran != "video audio (1,2)-(3,4)" {
		t.Errorf("they ran %q", ran)
	}
}
