package popups

import (
	"image"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/some-du6e/clack/internal/ui/theme"
)

// A button a little wider than its word and its arrow shows the whole word.
func TestProfileButtonKeepsItsWord(t *testing.T) {
	th := theme.New(false)
	var cut []string
	theme.CutHook = func(s string, _ int) { cut = append(cut, s) }
	defer func() { theme.CutHook = nil }()
	for _, size := range []BtnSize{BtnSmall, BtnMedium} {
		for extra := 0; extra < 40; extra++ {
			gtx := layout.Context{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(400, 100))}
			s := pfBtnSpec{c: new(widget.Clickable), label: "Huddle", lead: "headphones", caret: true}
			pfBtn(gtx, th, size, s, pfBtnNatural(gtx, th, pfMetrics(size), s)+extra)
			if len(cut) > 0 {
				t.Fatalf("size %v, %d px to spare: %q was cut", size, extra, cut)
			}
		}
	}
}
