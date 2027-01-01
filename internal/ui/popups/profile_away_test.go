package popups

import (
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/slack"
)

// The automatic reply of who is out of office is cut on their card, whose link opens the
// profile, and less in the profile, whose link shows the rest there.
func TestAwayReply(t *testing.T) {
	dtRichStyle(t)
	h, _ := pfEnv(t)
	now := time.Now()
	reply := strings.Repeat("Back on Monday. ", 60)
	u := core.User{ID: "U1", StatusText: "Out &amp; about", StatusEmoji: ":palm_tree:", StatusCanonical: slack.OutOfOffice,
		StatusExp: now.AddDate(0, 0, 20).Unix(), OOOMessage: actOOOBlocks(reply)}
	opened, edited := 0, 0
	for _, c := range []struct {
		name, more string
		most       int
		f          func()
	}{{"card", "See more", pfAwayCard, func() { opened++ }}, {"profile", "Show more", pfAwayProfile, nil}} {
		var b pfAway
		var r input.Router
		var ops op.Ops
		frame := func() {
			ops.Reset()
			gtx := layout.Context{Ops: &ops, Source: r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Now: time.Now(),
				Constraints: layout.Constraints{Max: image.Pt(308, 2000)}}
			b.layout(gtx, h, h.Theme(), colorsOf(h.Theme()), u, c.f, func() { edited++ })
			r.Frame(&ops)
		}
		says := func() string { frame(); return strings.TrimSpace(b.v.TextRange(0, b.v.PlainLen())) }
		click := func() {
			l := b.v.LinkRects()
			if len(l) == 0 {
				t.Fatalf("%s: no link", c.name)
			}
			p := f32.Pt(float32(l[0].R.Min.X+l[0].R.Dx()/2), float32(l[0].R.Min.Y+l[0].R.Dy()/2))
			off := f32.Pt(16+1+20+10, 12+1+22+8) // where the reply is in the box
			r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: p.Add(off)},
				pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p.Add(off)},
				pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: p.Add(off)})
			frame()
		}
		got := says()
		if text, ok := strings.CutSuffix(got, "… "+c.more); !ok || len(text) != c.most || !strings.HasPrefix(reply, text) {
			t.Errorf("%s: %q", c.name, got)
		}
		click()
		if c.f != nil {
			if opened != 1 || b.open {
				t.Errorf("%s: opened %d times, all of it here: %v", c.name, opened, b.open)
			}
			continue
		}
		if got = says(); !strings.HasPrefix(got, strings.TrimSpace(reply)) || !strings.HasSuffix(got, "Show less") {
			t.Errorf("%s, all of it: %q", c.name, got)
		}
		click()
		if got = says(); !strings.HasSuffix(got, c.more) {
			t.Errorf("%s, again: %q", c.name, got)
		}
		b.edit.Click()
		frame()
		if edited != 1 {
			t.Errorf("edited %d times", edited)
		}
		u.OOOMessage = actOOOBlocks("Short.")
		if got = says(); got != "Short." {
			t.Errorf("another reply: %q", got)
		}
		u.OOOMessage = "not json"
		frame()
	}
	if got, want := pfAwayText(u, now), "Out & about until "+ReturnDate(time.Unix(u.StatusExp, 0), now); got != want {
		t.Errorf("%q, want %q", got, want)
	}
	u.StatusExp = 0
	if got := pfAwayText(u, now); got != "Out & about" {
		t.Errorf("with no end: %q", got)
	}
}
