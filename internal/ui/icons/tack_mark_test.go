package icons

import (
	"image"
	"image/color"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"
)

// In Tack the app's own mark stands where Slack's logo would.
func TestOwnMark(t *testing.T) {
	var drawn []string
	DrawHook = func(n string) { drawn = append(drawn, n) }
	defer func() { DrawHook = nil; SetOwnMark(false) }()
	gtx := layout.Context{Ops: new(op.Ops), Constraints: layout.Exact(image.Pt(40, 40))}
	for _, on := range []bool{false, true} {
		SetOwnMark(on)
		Get("slack-logo")(gtx, 20, color.NRGBA{A: 255})
		Art(gtx, "slack-logo-mark", 20)
	}
	want := []string{"slack-logo", "slack-logo-mark", "tack-logo", "tack-mark"}
	for i, w := range want {
		if i >= len(drawn) || drawn[i] != w {
			t.Fatalf("drew %v, want %v", drawn, want)
		}
	}
}
