package teams

import (
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

var aligned = regexp.MustCompile(`text-align:\s*(left|center|right)`)

// table is a table somebody wrote, as Slack's. A mail's layout is made of
// tables too: one of a single row or column, or with others inside, isn't read
// as one, and its text goes line by line.
func (w *blockWriter) table(n *html.Node) bool {
	var rows [][]*html.Node
	nested := false
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != html.ElementNode {
				continue
			}
			switch c.Data {
			case "table":
				nested = true
				return
			case "tr":
				rows = append(rows, nil)
			case "td", "th":
				if len(rows) == 0 {
					rows = append(rows, nil)
				}
				rows[len(rows)-1] = append(rows[len(rows)-1], c)
			}
			walk(c)
		}
	}
	walk(n)
	wide := 0
	for _, r := range rows {
		wide = max(wide, len(r))
	}
	if nested || len(rows) < 2 || wide < 2 {
		return false
	}
	out := obj{"type": "table"}
	var all []any
	for _, r := range rows {
		cells := make([]any, 0, wide)
		for _, td := range r {
			cells = append(cells, w.cell(td))
		}
		for len(cells) < wide {
			cells = append(cells, obj{"type": "raw_text", "text": ""})
		}
		all = append(all, cells)
	}
	out["rows"] = all
	// Teams breaks a cell's lines: Slack keeps each on one unless told
	var columns []any
	for _, td := range rows[len(rows)-1] {
		align := "left"
		if m := aligned.FindStringSubmatch(strings.ToLower(attr(td, "style"))); m != nil {
			align = m[1]
		}
		columns = append(columns, obj{"align": align, "is_wrapped": true})
	}
	out["column_settings"] = columns
	w.flush()
	w.out = append(w.out, out)
	return true
}

func (w *blockWriter) cell(td *html.Node) obj {
	in := &blockWriter{resolve: w.resolve, org: w.org}
	in.children(td, style{bold: td.Data == "th"}, "")
	in.flush()
	if len(in.out) == 0 {
		return obj{"type": "raw_text", "text": ""}
	}
	return obj{"type": "rich_text", "elements": in.out}
}

// header is one of a message's own titles.
func (w *blockWriter) header(n *html.Node) bool {
	in := &blockWriter{resolve: w.resolve, org: w.org}
	in.children(n, style{}, "")
	in.flush()
	if len(in.out) != 1 || in.out[0].(obj)["type"] != "rich_text_section" {
		return len(in.out) == 0
	}
	w.flush()
	w.gap = 0
	w.out = append(w.out, obj{"type": "rich_text_header", "level": int(n.Data[1] - '0'), "elements": in.out[0].(obj)["elements"]})
	return true
}

// blocksOf are a message's blocks: what is text together, and its tables between.
func blocksOf(out []any) []any {
	var blocks, text []any
	done := func() {
		if len(text) > 0 {
			blocks = append(blocks, obj{"type": "rich_text", "elements": text})
		}
		text = nil
	}
	for _, e := range out {
		if e.(obj)["type"] == "table" {
			done()
			blocks = append(blocks, e)
			continue
		}
		text = append(text, e)
	}
	done()
	return blocks
}

// tableLines is a table as text, a line for each row.
func tableLines(t obj, inline func([]any) string) []string {
	var lines []string
	for _, r := range t["rows"].([]any) {
		var cells []string
		for _, c := range r.([]any) {
			in, _ := c.(obj)["elements"].([]any)
			cells = append(cells, strings.ReplaceAll(inline(in), "\n", " "))
		}
		lines = append(lines, strings.TrimRight(strings.Join(cells, "  "), " "))
	}
	return lines
}
