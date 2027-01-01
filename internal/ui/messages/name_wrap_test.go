package messages

import (
	"image"
	"testing"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/some-du6e/clack/internal/ui/theme"
)

// In a thread's narrow pane the time goes under a name that leaves it no room, and isn't cut
// at the edge.
func TestTimeUnderALongName(t *testing.T) {
	th := theme.New(false)
	rc := &rowCtx{h: themeHost{th: th}, th: th, c: colorsFor(th), now: time.Unix(1700000100, 0), selfID: "U1", usersRev: 1, thread: true, header: true,
		origin: func(p image.Point) image.Point { return p }}
	rc.st = styleFor(rc.h)
	line := func(name string, w int) (layout.Dimensions, int) {
		e := testRowEntry("1700000000.000100")
		r := newRow(&e)
		gtx := layout.Context{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(w, 2000)), Now: rc.now}
		r.layout(gtx, rc) // the row knows its context from here on
		r.name = name
		gtx.Constraints = layout.Constraints{Max: image.Pt(w, 2000)}
		return r.nameLineEnd(gtx, true, 8)
	}
	const long = "Maria Fernanda Albuquerque"
	one, _ := line("Ana", 240)
	if d, end := line(long, 600); d.Size.Y != one.Size.Y || end <= 240 {
		t.Errorf("with room: %v tall (one line is %v), ends at %d", d.Size.Y, one.Size.Y, end)
	}
	d, end := line(long, 240)
	if d.Size.Y != 2*one.Size.Y || end > 240 || end < 150 { // it ends where the name does, for what a plugin puts after it
		t.Errorf("without: %v tall (one line is %v), ends at %d of 240", d.Size.Y, one.Size.Y, end)
	}
	if got, want := d.Size.Y-d.Baseline, one.Size.Y-one.Baseline; got != want {
		t.Errorf("the name's baseline is at %d, and was at %d", got, want)
	}
}
