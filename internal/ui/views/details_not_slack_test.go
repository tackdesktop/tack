package views

import (
	"slices"
	"testing"

	"github.com/some-du6e/clack/internal/fakeslack"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// A channel of a workspace that isn't Slack's has no apps and no workflows of
// Slack's in its details, and its tabs aren't changed there: the bar over the
// messages shows them.
func TestDetailsWithoutSlacksApps(t *testing.T) {
	app, _ := vkFake(t, nil)
	h := &cdTestHost{app: app, th: theme.New(false)}
	kinds := func() []int { return NewChannelDetails(h, fakeslack.ViewsChannel).tabKinds }
	if k := kinds(); !slices.Contains(k, cdAutomations) || !slices.Contains(k, cdTabs) {
		t.Fatalf("Slack's own lost a tab: %v", k)
	}
	app.NotSlack = true
	if k := kinds(); slices.Contains(k, cdAutomations) || slices.Contains(k, cdApps) || slices.Contains(k, cdTabs) || !slices.Contains(k, cdMembers) {
		t.Errorf("%v", k)
	}
}
