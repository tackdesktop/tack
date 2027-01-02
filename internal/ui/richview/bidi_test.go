package richview

import (
	"image"
	"slices"
	"strings"
	"testing"

	"gioui.org/f32"
	"gioui.org/font"

	rt "github.com/some-du6e/clack/internal/richtext"
)

// Words that run from the right have their letters in their own box, read from its right.
func TestWordFromRight(t *testing.T) {
	st := newTestStyle()
	k := (&lay{st: st, scale: 1, spx: 1}).faceFor(font.Font{Typeface: st.Face}, 15, 0)
	w := st.word(k, "שלום")
	if !w.fromRight || st.word(k, "hello").fromRight {
		t.Fatal("which way it runs")
	}
	for i, g := range w.glyphs {
		if g.X < 0 || f2f(g.X+g.Advance) > w.adv+.1 {
			t.Errorf("letter %d is from %v to %v of %v", i, g.X, g.X+g.Advance, w.adv)
		}
	}
	if w.fromLeft()[0].X != 0 { // the outline is drawn from where its first glyph is
		t.Error("drawn from its right")
	}
	if a, b := w.caretX(0), w.caretX(4); a < w.adv-.1 || b > .1 {
		t.Errorf("it starts at %v and ends at %v of %v", a, b, w.adv)
	}
	if a, b := w.runeAt(w.adv-1), w.runeAt(1); a != 0 || b != 4 {
		t.Errorf("before its first letter is %d, after its last %d", a, b)
	}
	head, tail, n := st.split(k, w, w.adv*.6)
	if head.str != "של" || tail == nil || tail.str != "ום" || n != 4 {
		t.Errorf("cut in %q and the rest, %d bytes", head.str, n)
	}
}

// A paragraph runs as its first letter does, and a line with both ways is read in each.
func TestLinesBothWays(t *testing.T) {
	st := newTestStyle()
	const width = 600
	shown := func(t *testing.T, text string) (*View, []string) {
		t.Helper()
		v := layoutAt(st, doc(rt.Block{Kind: rt.Paragraph, Spans: []rt.Span{{Kind: rt.Text, Text: text}}}), Options{}, width)
		fs := textFrags(&v.d)
		slices.SortFunc(fs, func(a, b *frag) int { return int(a.x - b.x) })
		var out []string
		for i, f := range fs {
			if i > 0 && f.x < fs[i-1].x+fs[i-1].w-.1 {
				t.Errorf("%q is over %q", f.sh.str, fs[i-1].sh.str)
			}
			out = append(out, f.sh.str)
		}
		return v, out
	}
	for _, c := range []struct {
		name, text, want string
		right            bool
	}{
		{"all from the right", "אחת שתיים שלוש", "שלוש שתיים אחת", true},
		{"with a name", "אחת hello world שתיים", "שתיים hello world אחת", true},
		{"with a number", "אחת 12 שתיים", "שתיים 12 אחת", true},
		{"within a line from the left", "see אחת שתיים now", "see שתיים אחת now", false},
		{"a number after them", "see אחת 12 now", "see 12 אחת now", false},
		{"from the left", "one two", "one two", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			v, got := shown(t, c.text)
			if s := strings.Join(got, " "); s != c.want {
				t.Errorf("from left to right: %q, want %q", s, c.want)
			}
			fs := textFrags(&v.d)
			last := slices.MaxFunc(fs, func(a, b *frag) int { return int(a.x + a.w - b.x - b.w) })
			if at := last.x + last.w; (at > width-2) != c.right {
				t.Errorf("it ends at %v of %d", at, width)
			}
			for _, f := range fs { // each is found where it is
				a, b := v.WordAtPoint(f32.Pt(f.x+f.w/2, float32(f.top+f.bot)/2))
				if s := v.TextRange(a, b); s != f.sh.str {
					t.Errorf("the word at %q is %q", f.sh.str, s)
				}
			}
			if v.SetSelection(0, v.PlainLen()); v.SelectedText() != c.text {
				t.Errorf("copies %q", v.SelectedText())
			}
		})
	}
}

// A pill keeps its sides, whichever way the line runs.
func TestPillFromRight(t *testing.T) {
	st := newTestStyle()
	v := layoutAt(st, doc(rt.Block{Kind: rt.Paragraph, Spans: []rt.Span{{Kind: rt.Text, Text: "אחת "}, {Kind: rt.Text, Text: "code", Style: rt.Code}, {Kind: rt.Text, Text: " שתיים"}}}), Options{}, 400)
	f := findFrag(t, &v.d, "code")
	r := fragRect(f)
	at := slices.IndexFunc(v.d.boxes, func(b box) bool { return b.inline })
	if at < 0 {
		t.Fatal("no chip")
	}
	b := v.d.boxes[at].r
	if !r.In(image.Rect(b.Min.X-1, r.Min.Y, b.Max.X+1, r.Max.Y)) || b.Dx() > r.Dx()+14 {
		t.Errorf("the chip is %v, its word %v", b, r)
	}
}

// Each box is around its own words, whatever is beside it on the line.
func TestBoxesFromRight(t *testing.T) {
	st := newTestStyle()
	code := rt.Span{Kind: rt.Text, Text: "npm ci", Style: rt.Code}
	say := func(s string) rt.Span { return rt.Span{Kind: rt.Text, Text: s} }
	name := func(id, s string) rt.Span { return rt.Span{Kind: rt.User, ID: id, Text: s} }
	for what, c := range map[string]struct {
		spans []rt.Span
		want  []string
	}{
		"code after a Latin word":       {[]rt.Span{say("הרץ את make "), code, say(" עכשיו")}, []string{"npm ci"}},
		"code before one":               {[]rt.Span{say("הרץ את "), code, say(" again עכשיו")}, []string{"npm ci"}},
		"code by itself":                {[]rt.Span{say("הרץ את "), code, say(" עכשיו")}, []string{"npm ci"}},
		"a name after a Latin word":     {[]rt.Span{say("תגיד hello "), name("U1", "@Ana"), say(" עכשיו")}, []string{"@Ana"}},
		"two names":                     {[]rt.Span{say("תודה "), name("U1", "@Ana"), say(" "), name("U2", "@Bob"), say(" עכשיו")}, []string{"@Ana", "@Bob"}},
		"a name in Hebrew":              {[]rt.Span{say("hello "), name("U1", "@דנה כהן"), say(" bye")}, []string{"@דנה כהן"}},
		"a name in Hebrew between them": {[]rt.Span{say("תודה "), name("U1", "@דנה"), say(" רבה")}, []string{"@דנה"}},
	} {
		v := layoutAt(st, doc(rt.Block{Kind: rt.Paragraph, Spans: c.spans}), Options{}, 600)
		var got []string
		for _, b := range v.d.boxes {
			under, wide := []string{}, 0
			for _, f := range textFrags(&v.d) {
				if r := fragRect(f); r.Min.X < b.r.Max.X-1 && r.Max.X > b.r.Min.X+1 {
					under, wide = append(under, f.sh.str), wide+r.Dx()
				}
			}
			if s := strings.Join(under, " "); b.r.Dx() < wide+2 || b.r.Dx() > wide+24 {
				t.Errorf("%s: the box of %q is %d wide, its words %d", what, s, b.r.Dx(), wide)
			} else {
				got = append(got, s)
			}
		}
		if slices.Sort(got); !slices.Equal(got, c.want) {
			t.Errorf("%s: the boxes are around %q", what, got)
		}
	}
}

// A box that wraps is closed where its words start and where they end: on the right and on the
// left, in a paragraph that runs from the right.
func TestWrappedFromRight(t *testing.T) {
	st := newTestStyle()
	for what, c := range map[string]struct {
		before, code string
		fromRight    bool
	}{
		"Hebrew":             {"תגיד לכולם ", "קוד ארוך מאוד שלא נכנס בשורה אחת", true},
		"Latin after Hebrew": {"תגיד לכולם ", "npm install that is long for one line", true},
		"Hebrew after Latin": {"tell them all ", "קוד ארוך מאוד שלא נכנס בשורה אחת", false},
		"Latin":              {"tell them all ", "npm install that is long for one line", false},
	} {
		v := layoutAt(st, doc(rt.Block{Kind: rt.Paragraph, Spans: []rt.Span{{Kind: rt.Text, Text: c.before}, {Kind: rt.Text, Text: c.code, Style: rt.Code}}}), Options{}, 250)
		bs := v.d.boxes
		if len(bs) < 2 {
			t.Fatalf("%s: %d boxes", what, len(bs))
		}
		first, last := bs[0], bs[len(bs)-1]
		if c.fromRight {
			first, last = last, first
		}
		// first is the one closed at the left, last the one at the right
		if first.corners[0] == 0 || first.corners[1] != 0 || first.cut != cutEnd || last.corners[0] != 0 || last.corners[1] == 0 || last.cut != cutStart {
			t.Errorf("%s: closed at the left %+v, at the right %+v", what, first, last)
		}
	}
}
