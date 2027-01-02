package richview

import (
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"

	rt "github.com/some-du6e/clack/internal/richtext"
)

// tableView is the view of v's first table that is in one of its own.
func tableView(v *View) *View { return v.d.tables[0].st.cards[0] }

func tableDoc(wrapped bool, rows ...string) rt.Doc {
	b := rt.Block{Kind: rt.Table, Kit: true}
	for _, r := range rows {
		var cells [][]rt.Span
		for _, c := range strings.Split(r, "|") {
			cells = append(cells, []rt.Span{{Kind: rt.Text, Text: c}})
			if len(b.Rows) == 0 {
				b.ColWrap = append(b.ColWrap, wrapped)
			}
		}
		b.Rows = append(b.Rows, cells)
	}
	return doc(rt.Block{Kind: rt.Paragraph, Spans: []rt.Span{{Kind: rt.Text, Text: "before"}}}, b)
}

// Columns that wrap share the message's width, and none cuts a word; those that don't keep
// their lines whole, and the table scrolls.
func TestTableColumns(t *testing.T) {
	st := newTestStyle()
	words := []string{"Service|Environment|What was seen in the last window|p95", "checkout|production|nothing new since the last version, look again tomorrow morning|240"}
	v := layoutAt(st, tableDoc(true, words...), Options{}, 420)
	if len(v.d.tables) != 0 || v.d.size.X > 420 {
		t.Fatalf("%d tables apart, %d wide: it fits in 420", len(v.d.tables), v.d.size.X)
	}
	for _, w := range []string{"checkout", "production", "Environment", "240"} {
		findFrag(t, &v.d, w)
	}
	v = layoutAt(st, tableDoc(true, words...), Options{}, 200)
	if len(v.d.tables) != 1 || v.d.size.X > 200 {
		t.Fatalf("%d tables apart, %d wide, in 200", len(v.d.tables), v.d.size.X)
	}
	for _, w := range []string{"checkout", "production", "Environment"} {
		findFrag(t, &tableView(v).d, w)
	}
	if n := tableView(v).d.size.Y; n > 2*28+3*22 { // and as it scrolls, its sentence has room
		t.Errorf("it is %d tall", n)
	}
	v = layoutAt(st, tableDoc(false, words...), Options{}, 420)
	if len(v.d.tables) != 1 {
		t.Fatal("a row in one line doesn't fit in 420")
	}
	if n := len(tableView(v).d.lines); n != 8 {
		t.Errorf("%d lines in 8 cells", n)
	}
}

// A wide table goes sideways under the wheel, and its text is the message's: a selection
// goes through it, and copies it.
func TestTableSideways(t *testing.T) {
	h := &dtHandler{}
	hs := newHarness(tableDoc(false, "First column here|Second column here|Third column here|Fourth column here", "a1|b1|c1|d1"), h)
	hs.v.External = true
	hs.frame()
	s := hs.v.d.tables[0]
	own := tableView(hs.v)
	at := f32.Pt(200, float32(s.r.Min.Y)+40)
	wheel := func(x float32, when time.Duration) {
		NoteWheel(when, time.Time{})
		hs.send(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: at, Scroll: f32.Pt(x, 0), Time: when})
	}
	wheel(60, time.Second)
	if s.st.scroll != 60 {
		t.Fatalf("scrolled %v, want 60", s.st.scroll)
	}
	wheel(9000, 2*time.Second)
	if want := float32(own.d.size.X - 400); s.st.scroll != want {
		t.Errorf("at the end: %v, want %v", s.st.scroll, want)
	}
	d1 := fragRect(findFrag(t, &own.d, "d1"))
	p := f32.Pt(float32(d1.Min.X)-s.st.scroll+1, float32(d1.Min.Y+s.r.Min.Y)+3)
	a, b := hs.v.WordAtPoint(p)
	if got := hs.v.TextRange(a, b); got != "d1" {
		t.Errorf("the word under the pointer is %q", got)
	}
	hs.v.SetSelection(0, hs.v.PlainLen())
	hs.frame()
	if got := hs.v.SelectedText(); !strings.Contains(got, "before") || !strings.Contains(got, "a1\tb1\tc1\td1") {
		t.Errorf("selected %q", got)
	}
	if own.selA != 0 || own.selB != own.PlainLen() {
		t.Errorf("the table shows %d to %d of %d selected", own.selA, own.selB, own.PlainLen())
	}
	hs.v.ClearSelection()
	if hs.frame(); own.HasSelection() {
		t.Error("the table keeps the selection")
	}
}

// The pointer over a table has Download and Copy, which take every row; a long one opens
// whole with a press anywhere on it.
func TestTableActions(t *testing.T) {
	h := &dtHandler{}
	rows := []string{"Name|Value"}
	for i := range 12 {
		rows = append(rows, string(rune('a'+i))+"|=1+1")
	}
	hs := newHarness(tableDoc(true, rows...), h)
	s := hs.v.d.tables[0]
	in := func(r image.Rectangle) f32.Point {
		return f32.Pt(float32(r.Min.X+r.Max.X)/2, float32(r.Min.Y+r.Max.Y)/2)
	}
	click := func(p f32.Point) {
		hs.send(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: p})
		hs.send(press(p, 0), pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: p})
	}
	click(f32.Pt(20, float32(s.r.Min.Y)+60))
	if len(h.acts) != 1 || h.acts[0] != "table" || len(h.ctls[0].Block.Rows) != 13 {
		t.Fatalf("a press on it: %q", h.acts)
	}
	_, bs := hs.v.barRects(0)
	click(in(bs[0]))
	if len(h.acts) != 2 || h.acts[1] != "download" {
		t.Errorf("Download: %q", h.acts)
	}
	click(in(bs[1]))
	if len(h.acts) != 2 {
		t.Errorf("Copy went to the handler too: %q", h.acts)
	}
	_, data, ok := hs.r.WriteClipboard()
	if got := string(data); !ok || strings.Count(got, "\n") != 12 || !strings.HasPrefix(got, "Name\tValue\na\t'=1+1\n") {
		t.Errorf("copied %q", got)
	}
}

// A table that scrolls has a view of its own: what is under the pointer in it, and the links
// of its copy, are found as in one that fits.
func TestTableLinks(t *testing.T) {
	st := newTestStyle()
	b := rt.Block{Kind: rt.Table, Kit: true, Rows: [][][]rt.Span{
		{{{Kind: rt.Text, Text: "Service"}}, {{Kind: rt.Text, Text: "Where it is written down"}}},
		{{{Kind: rt.Text, Text: "make", Style: rt.Code}}, {{Kind: rt.Link, URL: "https://contoso.example/", Text: "a page with a long title"}}},
	}}
	for _, w := range []int{600, 150} {
		v := layoutAt(st, doc(b), Options{}, w)
		d, off := &v.d, image.Point{}
		if apart := len(v.d.tables) > 0; apart != (w == 150) {
			t.Fatalf("%d wide, it is apart: %v", w, apart)
		} else if apart {
			d, off = &tableView(v).d, v.d.tables[0].r.Min
		}
		on := func(word string) f32.Point {
			f := findFrag(t, d, word)
			return f32.Pt(f.x+2+float32(off.X), float32(f.top+f.bot)/2+float32(off.Y))
		}
		if h := v.HitAt(on("a")); h.Kind != HitLink || h.URL != "https://contoso.example/" {
			t.Errorf("%d wide, under the pointer is %+v", w, h)
		}
		if s, _, ok := v.CodeAt(on("make")); !ok || s != "make" {
			t.Errorf("%d wide, the code is %q", w, s)
		}
		full, clean := v.HTMLRange(0, v.PlainLen())
		if !strings.Contains(full, `href="https://contoso.example/"`) || !strings.Contains(clean, `href="https://contoso.example/"`) {
			t.Errorf("%d wide, its copy has no link: %s", w, full)
		}
	}
}
