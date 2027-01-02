package richtext

import "strings"

// TSV is a table's rows as those of a sheet, as Slack writes them
// (convertTableBlockToTsv with escapeFormulas): what would be a formula there is kept as
// text, and a cell with a tab, a quote or a line break is quoted.
func (b *Block) TSV() string {
	rows := make([]string, 0, len(b.Rows))
	for _, r := range b.Rows {
		cells := make([]string, 0, len(r))
		for _, c := range r {
			cells = append(cells, sheetCell(strings.TrimRight(SpansText(Expand(c)), "\n")))
		}
		rows = append(rows, strings.Join(cells, "\t"))
	}
	return strings.Join(rows, "\n")
}

func sheetCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r'", rune(s[0])) {
		if rest := strings.TrimLeft(s, "'"); s[0] != '\'' || rest != "" && strings.ContainsRune("=+-@\t\r", rune(rest[0])) {
			s = "'" + s
		}
	}
	if strings.ContainsAny(s, "\t\"\r\n") {
		s = `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	return s
}
