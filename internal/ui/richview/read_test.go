package richview

import (
	"image"
	"slices"
	"strings"
	"testing"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"

	rt "github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/ui/aloud"
)

// What can be clicked in a message is there by itself for a screen reader, under its own
// name, and what it clicks is that and not what is beside it. The message is read whole.
func TestReadParts(t *testing.T) {
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	st := newTestStyle()
	span := func(kind rt.SpanKind, text, url string) rt.Span { return rt.Span{Kind: kind, Text: text, URL: url} }
	d := doc(
		rt.Block{Kind: rt.Paragraph, Spans: []rt.Span{
			span(rt.Text, "see ", ""), span(rt.Link, "the new guide", "https://docs.test/guide"), span(rt.Text, " and ", ""),
			{Kind: rt.User, Text: "@Ana", ID: "U2"}, span(rt.Text, " too", ""),
		}},
		fileBlock(&rt.File{ID: "F1", Name: "plan.pdf", PrettyType: "PDF", Mode: "hosted"}),
		fileBlock(&rt.File{ID: "F2", Name: "team.png", IsImage: true, Mode: "hosted", Thumb: &rt.Image{URL: "https://files.test/i.png", Alt: "the team", W: 400, H: 200}}),
	)
	whole := ""
	read := func(o Options) (names []string, v *View) {
		v = New(d, o)
		var (
			r   input.Router
			ops op.Ops
		)
		size := image.Pt(600, 700)
		gtx := layout.Context{Ops: &ops, Source: r.Source(), Constraints: layout.Constraints{Max: size}}
		gtx.Metric.PxPerDp, gtx.Metric.PxPerSp = 1, 1
		dims := v.Layout(gtx, st, &downloads{})
		aloud.RowOf(&ops, dims.Size, "9.0")
		r.Frame(&ops)
		for _, it := range aloud.Read(&r, size) {
			if it.ID == "9.0" {
				whole = it.Name
			} else if it.Kind == aloud.Button {
				names = append(names, it.Name)
			}
		}
		return names, v
	}
	o := Options{Channel: "C1", TS: "9.0", Parts: true}
	got, _ := read(o)
	for _, want := range []string{"the new guide", "@Ana", "Toggle 2 attachments", "Download all", "plan.pdf", "the team"} {
		if n := len(slices.DeleteFunc(slices.Clone(got), func(s string) bool { return s != want })); n != 1 {
			t.Errorf("%d buttons are called %q: %q", n, want, got)
		}
	}
	if !strings.Contains(whole, "see the new guide and @Ana too") || !strings.Contains(whole, "plan.pdf") {
		t.Errorf("the message is read %q", whole)
	}
	o.Parts = false
	if got, _ := read(o); len(got) > 0 {
		t.Errorf("where the row is the button there are %q", got)
	}
}
