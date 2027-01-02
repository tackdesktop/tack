package richtext

import "testing"

func TestTableTSV(t *testing.T) {
	cell := func(s string) []Span { return []Span{{Kind: Text, Text: s}} }
	b := Block{Kind: Table, Rows: [][][]Span{
		{cell("name"), cell("note")},
		{cell("=SUM(A1)"), {{Kind: Text, Text: "two"}, {Kind: Break}, {Kind: Text, Text: "lines"}}},
		{cell("-1"), cell(`says "no"`)},
		{cell("'=x"), cell("'quoted")},
		{nil, cell("a\tb")},
	}}
	want := "name\tnote\n'=SUM(A1)\t\"two\nlines\"\n'-1\t\"says \"\"no\"\"\"\n''=x\t'quoted\n\t\"a\tb\""
	if got := b.TSV(); got != want {
		t.Errorf("%q\nwant %q", got, want)
	}
}
