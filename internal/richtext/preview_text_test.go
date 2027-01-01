package richtext

import "testing"

func TestPreviewText(t *testing.T) {
	tx := func(s string) []Span { return []Span{{Kind: Text, Text: s}} }
	p := func(s string) Block { return Block{Kind: Paragraph, Spans: tx(s)} }
	table := Block{Kind: Table, Rows: [][][]Span{{tx("a"), tx("b")}}}
	clip := func(f *File) string {
		if f.Subtype == "slack_audio" {
			return "a clip"
		}
		return ""
	}
	for _, tc := range []struct {
		name   string
		in     []Block
		quotes bool
		want   string
		kinds  []BlockKind
		kept   bool // the document comes back as it was
	}{
		{name: "title, text and table", in: []Block{{Kind: RichHeader, Level: 2, Spans: tx("Title")}, p("text"), table, p("after")},
			want: "Title\ntext\nafter", kinds: []BlockKind{Paragraph}},
		{name: "code is its lines", in: []Block{p("run:"), {Kind: Preformatted, Spans: []Span{{Kind: Text, Text: "a\n\nb", Br: BrRawPre}}}},
			want: "run:\na\nb", kinds: []BlockKind{Paragraph}},
		{name: "lists have their marks", in: []Block{{Kind: List, Items: [][]Span{tx("x"), tx("y")}}, {Kind: List, Ordered: true, Items: [][]Span{tx("one"), tx("two")}}},
			want: "• x\n• y\n1. one\n2. two", kinds: []BlockKind{Paragraph}},
		{name: "blank lines go", in: []Block{{Kind: Paragraph, Spans: []Span{{Kind: Break}, {Kind: Text, Text: "a"}, {Kind: Break}, {Kind: Text, Text: "  "}, {Kind: Break}, {Kind: Break}, {Kind: Text, Text: "b"}, {Kind: Break}}}},
			want: "a\nb", kinds: []BlockKind{Paragraph}},
		{name: "a quote stays one", in: []Block{p("a"), {Kind: Quote, Spans: tx("q")}, p("b")}, quotes: true,
			want: "a\n> q\nb", kinds: []BlockKind{Paragraph, Quote, Paragraph}},
		{name: "a quote as text", in: []Block{p("a"), {Kind: Quote, Spans: tx("q")}, p("b")}, want: "a\nq\nb", kinds: []BlockKind{Paragraph}},
		{name: "text and a file: the text", in: []Block{p("see"), {Kind: FileBlock, File: &File{Title: "plan.pdf"}}}, want: "see", kinds: []BlockKind{Paragraph}},
		{name: "a file alone: its name", in: []Block{{Kind: FileBlock, File: &File{Name: "plan.pdf"}}}, want: "plan.pdf", kinds: []BlockKind{Paragraph}},
		{name: "a clip alone", in: []Block{{Kind: FileBlock, File: &File{Title: "x.m4a", Subtype: "slack_audio"}}}, want: "a clip", kinds: []BlockKind{Paragraph}},
		{name: "nothing to say", in: []Block{table}, want: PlainText(Doc{Blocks: []Block{table}}), kinds: []BlockKind{Table}, kept: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := Doc{Blocks: tc.in}
			before := PlainText(in)
			got, ok := PreviewText(in, tc.quotes, clip)
			if ok == tc.kept {
				t.Errorf("ok is %v", ok)
			}
			if s := PlainText(got); s != tc.want {
				t.Errorf("%q, want %q", s, tc.want)
			}
			if len(got.Blocks) != len(tc.kinds) {
				t.Fatalf("%d blocks, want %d", len(got.Blocks), len(tc.kinds))
			}
			for i, k := range tc.kinds {
				if got.Blocks[i].Kind != k {
					t.Errorf("block %d is of kind %d, want %d", i, got.Blocks[i].Kind, k)
				}
			}
			if PlainText(in) != before {
				t.Error("the document given was changed")
			}
		})
	}
}
