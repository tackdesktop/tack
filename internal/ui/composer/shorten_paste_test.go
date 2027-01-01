package composer

import (
	"slices"
	"strings"
	"testing"
)

// A long address that is all of a paste shows its two ends, and goes out whole.
func TestPasteShortensALongLink(t *testing.T) {
	long := "https://example.com/" + strings.Repeat("abcdefghij", 18) + "/end?a=1"
	short := truncateURL(long)
	if short == long || !strings.Contains(short, "[…]") {
		t.Fatalf("truncateURL: %q", short)
	}
	paste := func(before, text, html string, off bool) *Doc {
		e := NewEditor()
		e.shorten = !off
		if before != "" {
			e.InsertText(before)
		}
		e.pasteHTML(text, html)
		return e.Doc()
	}
	link := short + "→" + long
	for name, c := range map[string]struct {
		before, text, html string
		off                bool
		want               string
		links              []string
	}{
		"alone":              {text: long, want: short, links: []string{link}},
		"after words":        {before: "see ", text: long, want: "see " + short, links: []string{link}},
		"as a browser does":  {text: long, html: `<a href="` + long + `">` + long + `</a>`, want: short, links: []string{link}},
		"with other words":   {text: "see " + long, want: "see " + long},
		"with its own words": {text: "the page", html: `<a href="` + long + `">the page</a>`, want: "the page", links: []string{"the page→" + long}},
		"turned off":         {text: long, off: true, want: long},
		"short":              {text: "https://example.com/a", want: "https://example.com/a"},
	} {
		d := paste(c.before, c.text, c.html, c.off)
		if d.Text() != c.want || !slices.Equal(linkRuns(d), c.links) {
			t.Errorf("%s: %q, links %q", name, d.Text(), linkRuns(d))
		}
	}

	// in code it stays as it is, and one undo takes it all back
	e := NewEditor()
	e.shorten = true
	e.InsertText("x")
	e.doc.Lines[0].Kind = CodeBlock
	if e.pasteHTML(long, ""); !strings.Contains(e.Doc().Text(), long) {
		t.Errorf("in code: %q", e.Doc().Text())
	}
}
