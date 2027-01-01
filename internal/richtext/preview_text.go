package richtext

import (
	"strconv"
	"strings"
)

// PreviewText is d as Slack's SimpleRichTextPreview draws it (boot-shared
// GO1T, under collapseBlankLines): what the message says and nothing of how
// it is laid out. Each paragraph, title, item of a list ("• ", "1. ") and
// line of a code block is a line of plain text, one <br> apart, and blank
// lines are dropped. A quote stays a quote when quotes is set (withQuotes).
// A table, a picture, a card or a file has no line: with nothing else in the
// message, a file gives its name, and ok is false when not even that is there
// (the caller keeps d). d is not changed.
func PreviewText(d Doc, quotes bool, clip func(*File) string) (out Doc, ok bool) {
	out = d
	out.Blocks = nil
	var line []Span // the paragraph being put together
	flush := func() {
		if len(line) > 0 {
			out.Blocks = append(out.Blocks, Block{Kind: Paragraph, Spans: line})
			line = nil
		}
	}
	add := func(mark string, spans []Span) {
		for _, l := range spanLines(spans) {
			if len(line) > 0 {
				line = append(line, Span{Kind: Break, Br: BrLine})
			}
			if mark != "" {
				line = append(line, Span{Kind: Text, Text: mark})
				mark = ""
			}
			line = append(line, l...)
		}
	}
	var walk func(bs []Block)
	walk = func(bs []Block) {
		for i := range bs {
			b := &bs[i]
			switch b.Kind {
			case Quote:
				if quotes {
					flush()
					out.Blocks = append(out.Blocks, *b)
					continue
				}
				add("", b.Spans)
				walk(b.Children)
			case Paragraph, Preformatted, Header, RichHeader, Section:
				add("", b.Spans)
				walk(b.Children)
			case List:
				for j, it := range b.Items {
					mark := "• "
					if b.Ordered {
						mark = strconv.Itoa(j+1) + ". "
					}
					add(mark, it)
				}
			}
		}
	}
	walk(d.Blocks)
	flush()
	if len(out.Blocks) > 0 {
		return out, true
	}
	for i := range d.Blocks {
		if f := d.Blocks[i].File; f != nil {
			name := ""
			if clip != nil {
				name = clip(f)
			}
			if name = firstNonEmpty(name, f.Title, f.Name); name != "" {
				out.Blocks = []Block{{Kind: Paragraph, Spans: []Span{{Kind: Text, Text: name}}}}
				return out, true
			}
		}
	}
	return d, false
}

// spanLines cuts spans at their line breaks; a line with nothing on it is
// left out.
func spanLines(spans []Span) [][]Span {
	var out [][]Span
	var cur []Span
	end := func() {
		for i := range cur {
			if cur[i].Kind != Text || strings.TrimSpace(cur[i].Text) != "" {
				out = append(out, cur)
				break
			}
		}
		cur = nil
	}
	for _, sp := range Expand(spans) {
		if sp.Kind == Break {
			end()
			continue
		}
		cur = append(cur, sp)
	}
	end()
	return out
}
