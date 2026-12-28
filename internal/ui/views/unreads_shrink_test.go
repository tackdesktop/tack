package views

import (
	"image"
	"testing"

	"github.com/some-du6e/clack/internal/fakeslack"
)

// Mark as Read with the list focused, as a click on it leaves it, takes the
// conversation's messages out of the rows while they are being drawn. With the
// end of the list on screen the next row wasn't there any more, and the app
// closed: "index out of range".
func TestUnreadsShrinkWhileDrawn(t *testing.T) {
	v, _, e, _ := unrEnv(t, false, nil)
	e.click(image.Pt(500, 400))
	e.until(t, "the list's focus", func() bool { return v.focused })
	v.list.ScrollTo(len(v.rows))
	e.frame()
	e.frame()
	last, ok := unrHead(v, fakeslack.UnreadsDesignID)
	if p := v.list.Position; !ok || p.First+p.Count < len(v.rows) {
		t.Fatalf("the end isn't on screen: %+v of %d", p, len(v.rows))
	}
	n := len(v.rows)
	last.f.markBtn.Click()
	e.frame()
	e.frame()
	if len(v.rows) >= n {
		t.Fatalf("%d rows after Mark as Read, from %d", len(v.rows), n)
	}
}
