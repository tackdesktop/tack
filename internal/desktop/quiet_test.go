package desktop

import (
	"slices"
	"testing"
)

func TestPlanQuietly(t *testing.T) {
	for hidden, how := range map[bool]string{false: QuietShown, true: QuietHidden} {
		p := Plan{Relaunch: []string{"/usr/bin/open", "/Applications/Clack.app"}}
		if !p.Quietly(hidden) || !slices.Equal(p.Relaunch, []string{"/usr/bin/open", "-g", "/Applications/Clack.app", "--args", "-quiet-start=" + how}) {
			t.Errorf("hidden %v: %q", hidden, p.Relaunch)
		}
	}
	for _, r := range [][]string{nil, {"/opt/clack"}, {"/usr/bin/open", "-n", "/Applications/Clack.app"}} {
		if p := (Plan{Relaunch: r}); p.Quietly(false) || !slices.Equal(p.Relaunch, r) {
			t.Errorf("%q became %q", r, p.Relaunch)
		}
	}
}
