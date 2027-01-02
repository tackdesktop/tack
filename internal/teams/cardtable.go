package teams

import (
	"html"
	"regexp"
	"slices"
	"strings"

	"github.com/some-du6e/clack/internal/slack"
)

// The tables of an app's card, and the columns that make one, as Slack's table block, which
// it has in an attachment too.

// table is an Adaptive Card's Table.
func (w *cardWriter) table(o map[string]any) {
	var rows [][]string
	var aligns []string
	for _, c := range items(o["columns"]) {
		aligns = append(aligns, alignOf(c, "horizontalCellContentAlignment", o))
	}
	for _, r := range items(o["rows"]) {
		var cells []string
		for i, c := range items(r["cells"]) {
			in := cardWriter{a: slack.Attachment{Title: "x"}}
			for _, x := range items(c["items"]) {
				in.adaptive(x)
				if a := str(x, "horizontalAlignment"); a != "" && i < len(aligns) && aligns[i] == "left" {
					aligns[i] = alignOf(x, "horizontalAlignment", nil)
				}
			}
			for _, f := range in.a.Fields {
				in.lines = append(in.lines, strings.TrimSpace(f.Title+" "+f.Value))
			}
			cells = append(cells, strings.Join(append(in.lines, in.links...), "\n"))
		}
		rows = append(rows, cells)
	}
	w.rows(rows, aligns, o["firstRowAsHeader"] != false)
}

func alignOf(o map[string]any, k string, or map[string]any) string {
	a := strings.ToLower(str(o, k))
	if a == "" && or != nil {
		a = strings.ToLower(str(or, k))
	}
	if a == "center" || a == "right" {
		return a
	}
	return "left"
}

// columns are texts side by side, as many in each column: apps write small tables so. Two
// columns with no heading are names and what they are, as facts are. Any other set goes one
// after another.
func (w *cardWriter) columns(cs []map[string]any) bool {
	if len(cs) < 2 {
		return false
	}
	var rows [][]string
	for i, c := range cs {
		its := items(c["items"])
		if i == 0 {
			rows = make([][]string, len(its))
		}
		if len(its) != len(rows) || len(its) < 2 || c["selectAction"] != nil || c["isVisible"] == false {
			return false
		}
		for j, x := range its {
			if str(x, "type") != "TextBlock" || x["isVisible"] == false || strings.Contains(str(x, "text"), "\n") {
				return false
			}
			t := cardText(str(x, "text"))
			if strings.EqualFold(str(x, "weight"), "bolder") {
				t = boldLine(t)
			}
			rows[j] = append(rows[j], t)
		}
	}
	heading := !slices.ContainsFunc(rows[0], func(s string) bool { return s != boldLine(s) || s == "" }) &&
		rows[1][0] != boldLine(rows[1][0])
	if len(cs) > 2 || heading {
		w.rows(rows, nil, heading)
		return true
	}
	for _, r := range rows {
		w.named(strings.TrimSuffix(strings.Trim(r[0], "*"), ":"), r[1])
	}
	return true
}

// rows is a table of cells in mrkdwn.
func (w *cardWriter) rows(rows [][]string, aligns []string, header bool) {
	wide := 0
	for _, r := range rows {
		wide = max(wide, len(r))
	}
	if wide == 0 {
		return
	}
	for _, r := range rows {
		if line := strings.TrimSpace(strings.ReplaceAll(strings.Join(r, "  |  "), "\n", " ")); strings.Trim(line, " |") != "" {
			w.lines = append(w.lines, line)
			if wide == 1 {
				w.block("section", r[0])
			}
		}
	}
	if wide == 1 { // a list of texts
		return
	}
	all := make([]any, 0, len(rows))
	for i, r := range rows {
		cells := make([]any, 0, wide)
		for j := range wide {
			c := ""
			if j < len(r) {
				c = r[j]
			}
			cells = append(cells, cardCell(c, header && i == 0))
		}
		all = append(all, cells)
	}
	columns := make([]any, 0, wide)
	for j := range wide {
		a := "left"
		if j < len(aligns) {
			a = aligns[j]
		}
		columns = append(columns, obj{"align": a, "is_wrapped": true})
	}
	w.pictureAlone()
	w.blocks = append(w.blocks, obj{"type": "table", "rows": all, "column_settings": columns})
}

var cellMarks = regexp.MustCompile(`<((?:https?|mailto|tel):[^|>]+)(?:\|([^>]*))?>|\*([^*\n]+)\*|\b_([^_\n]+)_\b|~([^~\n]+)~`)

// cardCell is what a cell says, which a table has as rich text: s is mrkdwn.
func cardCell(s string, bold bool) obj {
	if s == "" {
		return obj{"type": "raw_text", "text": ""}
	}
	var els []any
	put := func(text string, more obj, styles ...string) {
		if text == "" {
			return
		}
		el := obj{"type": "text", "text": html.UnescapeString(text)}
		for k, v := range more {
			el[k] = v
		}
		st := obj{}
		for _, k := range styles {
			st[k] = true
		}
		if bold {
			st["bold"] = true
		}
		if len(st) > 0 {
			el["style"] = st
		}
		els = append(els, el)
	}
	at := 0
	for _, m := range cellMarks.FindAllStringSubmatchIndex(s, -1) {
		put(s[at:m[0]], nil)
		at = m[1]
		group := func(n int) string {
			if m[2*n] < 0 {
				return ""
			}
			return s[m[2*n]:m[2*n+1]]
		}
		switch {
		case group(1) != "":
			name := group(2)
			if name == "" {
				name = group(1)
			}
			put(name, obj{"type": "link", "url": html.UnescapeString(group(1))})
		case group(3) != "":
			put(group(3), nil, "bold")
		case group(4) != "":
			put(group(4), nil, "italic")
		default:
			put(group(5), nil, "strike")
		}
	}
	put(s[at:], nil)
	return obj{"type": "rich_text", "elements": []any{obj{"type": "rich_text_section", "elements": els}}}
}
