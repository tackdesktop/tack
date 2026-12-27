package popups

import (
	"image"
	"slices"
	"testing"

	"github.com/some-du6e/clack/internal/core"
)

// In a workspace that isn't Slack's the app's own actions are rows of the
// message menu; there is no app to connect to.
func TestOwnShortcutsAreRows(t *testing.T) {
	h, _ := mkHostCounting(t)
	prev := MessageShortcuts
	var rows []MenuItem
	MessageShortcuts = func(Host, core.Message) []MenuItem { return rows }
	t.Cleanup(func() { MessageShortcuts = prev })
	actions := func() (out []string) {
		for _, it := range NewMessageMenuOpts(h, image.Pt(10, 10), mkMsg(false), MessageMenuOpts{}).items {
			out = append(out, it.Action)
		}
		return out
	}
	const connect = "connect_to_apps_actions_menu"
	if !slices.Contains(actions(), connect) {
		t.Error("Slack's menu lost Connect to apps")
	}
	h.a.NotSlack = true
	if slices.Contains(actions(), connect) {
		t.Error("Connect to apps is there with nothing in it")
	}
	rows = []MenuItem{{Action: "seen", Label: "Seen by"}, {Action: "translate", Label: "Translate"}}
	if got := actions(); !slices.Contains(got, "seen") || !slices.Contains(got, "translate") || slices.Contains(got, connect) {
		t.Errorf("%q", got)
	}
}
