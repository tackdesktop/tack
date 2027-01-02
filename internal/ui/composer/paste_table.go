package composer

import (
	"encoding/json"
	"image"
	"image/color"
	"regexp"
	"strings"
	"unicode/utf8"

	"gioui.org/font"
	"gioui.org/gesture"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
	"golang.org/x/net/html"

	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/icons"
	"github.com/some-du6e/clack/internal/ui/popups"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// Cells pasted from a spreadsheet are a table in the message, as in Slack (boot-shared,
// getPastedTable and convertTsvToTableBlock):
//
//   - What makes a table is its text: a tab between cells, two rows or more, two columns or
//     more, every row with as many. A list or an outline written with tabs is text, unless
//     the clipboard has it as a table too. Up to 100 rows, 20 columns and 10,000 characters.
//     Its first row is bold.
//   - It waits under the text as one tile (.p-draft_unfurls__unfurls--table_block, 260px):
//     "Table" over the first two rows. A click shows it whole, and the pointer on it has the
//     x that takes it out. A toast says "Table added as an attachment." with Undo, which
//     pastes the text instead.
//   - One a message: another asks "Paste as text instead?". One that is too big goes in as
//     text, and the toast offers a snippet.
//   - In code, in an edit, and with Paste as plain text, it is text.
//
// On Slack it goes as an attachment of the message ({blocks: [table]}), as the GIFs do.
// Elsewhere it is one of the message's own blocks, after its text, in a draft too.
//
// Nobody is called by a name or a @channel in a cell: a sheet is full of them.

const (
	tableRowsMost  = 100
	tableColsMost  = 20
	tableCharsMost = 10000
)

// draftTable is the table in the draft.
type draftTable struct {
	raw        json.RawMessage // its block
	head, next string          // its first rows, for the tile

	// UI goroutine only.
	hover  gesture.Hover
	open   gesture.Click
	remove widget.Clickable
	tip    popups.TipState
}

// sheetRows reads tab separated text as d3-dsv does: a cell in quotes may have tabs, lines
// and doubled quotes. One that goes on after the quote that closes, or whose quote doesn't
// close, isn't in quotes: it only begins with one, and has all that is written in it.
func sheetRows(s string) (rows [][]string) {
	row := []string{}
	for {
		cell, rest, quoted := "", "", false
		if strings.HasPrefix(s, `"`) {
			i := 1
			for i < len(s) {
				if s[i] != '"' {
					i++
				} else if i+1 < len(s) && s[i+1] == '"' {
					i += 2
				} else {
					break
				}
			}
			if i < len(s) && (i+1 == len(s) || s[i+1] == '\t' || s[i+1] == '\n') {
				cell, rest, quoted = strings.ReplaceAll(s[1:i], `""`, `"`), s[i+1:], true
			}
		}
		switch i := strings.IndexAny(s, "\t\n"); {
		case quoted:
		case i >= 0:
			cell, rest = s[:i], s[i:]
		default:
			cell = s
		}
		row = append(row, cell)
		if rest == "" {
			return append(rows, row)
		}
		if rest[0] == '\n' {
			rows, row = append(rows, row), []string{}
		}
		s = rest[1:]
	}
}

var (
	blankRows = regexp.MustCompile(`\n[\t\n]*$`)
	// listMark is a list's: a bullet, a number, a letter or a roman one
	listMark = regexp.MustCompile(`(?i)^(?:[•◦▪▫■□●○‣⁃∙·§o*+\-➢✓❖\x{f0a7}\x{f0b7}\x{f0d8}\x{f0fc}]|\(?(?:\d{1,3}|[a-z]|[ivxlcdm]{1,6})[.)])$`)
)

// sheetOf is pasted text as a table's rows, nil when it isn't one. big: it is, but it
// doesn't fit in a message.
func sheetOf(text, page string) (rows [][]string, big bool) {
	if !strings.Contains(text, "\t") {
		return nil, false
	}
	text = blankRows.ReplaceAllString(strings.Trim(text, "\n"), "")
	rows = sheetRows(text)
	if len(rows) < 2 || len(rows[0]) < 2 {
		return nil, false
	}
	marks, blanks := true, true
	for _, r := range rows {
		if len(r) != len(rows[0]) {
			return nil, false
		}
		first := strings.TrimSpace(r[0])
		marks, blanks = marks && listMark.MatchString(first), blanks && first == ""
	}
	if (marks || blanks) && !tableInPage(page, rows[0]) {
		return nil, false
	}
	n := utf8.RuneCountInString(text) - strings.Count(text, "\n") - strings.Count(text, "\t")
	return rows, n > tableCharsMost || len(rows) > tableRowsMost || len(rows[0]) > tableColsMost
}

// tableInPage is whether the clipboard's HTML has a table that starts with first.
func tableInPage(page string, first []string) bool {
	if !strings.Contains(strings.ToLower(page), "<table") {
		return false
	}
	root, err := html.Parse(strings.NewReader(page))
	if err != nil {
		return false
	}
	for n := range root.Descendants() {
		if n.Type != html.ElementNode || n.Data != "tr" {
			continue
		}
		var cells []string
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Data == "td" || c.Data == "th" {
				var b strings.Builder
				for t := range c.Descendants() {
					if t.Type == html.TextNode {
						b.WriteString(t.Data)
					}
				}
				cells = append(cells, strings.Join(strings.Fields(b.String()), ""))
			}
		}
		for i, s := range first {
			if i >= len(cells) || cells[i] != strings.Join(strings.Fields(s), "") {
				return false
			}
		}
		return true
	}
	return false
}

// tableBlock is rows as Slack's block.
func tableBlock(rows [][]string) json.RawMessage {
	type el = map[string]any
	var out [][]any
	for i, r := range rows {
		cells := make([]any, 0, len(r))
		for _, s := range r {
			if len(s) > 1 && s[0] == '\'' && strings.ContainsRune("=+-@'", rune(s[1])) { // a sheet's own mark for text
				s = s[1:]
			}
			rich := func(e el) el {
				return el{"type": "rich_text", "elements": []any{el{"type": "rich_text_section", "elements": []any{e}}}}
			}
			switch {
			case s != "" && i == 0:
				cells = append(cells, rich(el{"type": "text", "text": s, "style": el{"bold": true}}))
			case edIsURL(s):
				cells = append(cells, rich(el{"type": "link", "url": s}))
			default:
				cells = append(cells, el{"type": "raw_text", "text": s})
			}
		}
		out = append(out, cells)
	}
	var columns []el // as Teams has them: a cell's lines are broken
	for range rows[0] {
		columns = append(columns, el{"align": "left", "is_wrapped": true})
	}
	raw, _ := json.Marshal(el{"type": "table", "block_id": uuidv4(), "rows": out, "column_settings": columns})
	return raw
}

// newDraftTable is a table's block for the draft, nil when it has no rows.
func newDraftTable(raw json.RawMessage) *draftTable {
	var b struct {
		Rows [][]json.RawMessage `json:"rows"`
	}
	if json.Unmarshal(raw, &b) != nil || len(b.Rows) == 0 {
		return nil
	}
	line := func(i int) string {
		var out []string
		if i < len(b.Rows) {
			for _, c := range b.Rows[i] {
				out = append(out, slack.Said("", slack.WithTable(nil, c)))
			}
		}
		return strings.Join(out, ", ")
	}
	return &draftTable{raw: raw, head: line(0), next: line(1)}
}

// ---- in the draft ----

// draftTable is the draft's table, nil for none.
func (a *attachments) draftTable() *draftTable {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.table
}

// setTable has t be the draft's table (nil: none).
func (a *attachments) setTable(t *draftTable) {
	a.mu.Lock()
	a.table = t
	a.mu.Unlock()
	a.h.Invalidate()
	a.notify()
}

// takeTable is the draft's table for a message being sent, which leaves the draft.
func (a *attachments) takeTable() *draftTable {
	a.mu.Lock()
	defer a.mu.Unlock()
	t := a.table
	a.table = nil
	return t
}

// extras is how many GIFs and tables the draft has.
func (a *attachments) extras() int {
	n := a.gifCount()
	if a.draftTable() != nil {
		n++
	}
	return n
}

// tableInBlocks: the table is one of the message's own blocks.
func (c *Composer) tableInBlocks() bool { return c.api.a != nil && c.api.a.NotSlack }

// withTable puts t where a message or a draft of this workspace has it.
func (c *Composer) withTable(t *draftTable, blocks, atts json.RawMessage) (json.RawMessage, json.RawMessage) {
	switch {
	case t == nil:
		return blocks, atts
	case c.tableInBlocks():
		return slack.WithTable(blocks, t.raw), atts
	}
	one, _ := json.Marshal(map[string]any{"blocks": []json.RawMessage{t.raw}})
	return blocks, slack.WithTable(atts, one)
}

// tableFromDraft is the table of a draft saved with one.
func tableFromDraft(blocks, atts json.RawMessage) *draftTable {
	if raw := slack.TableOf(blocks); raw != nil {
		return newDraftTable(raw)
	}
	var all []struct {
		Blocks json.RawMessage `json:"blocks"`
	}
	_ = json.Unmarshal(atts, &all)
	for _, at := range all {
		if raw := slack.TableOf(at.Blocks); raw != nil {
			return newDraftTable(raw)
		}
	}
	return nil
}

// pasteTable takes a paste that is a table. False: it goes in as text.
func (c *Composer) pasteTable(text, page string) bool {
	if c.edit != nil || c.field != nil || c.noDraft() {
		return false
	}
	rows, big := sheetOf(text, page)
	asText := func() { // the field is another one by then, when this one was closed
		c := c.keeper()
		c.ed.pasteText(text)
		c.kept()
	}
	switch {
	case rows == nil:
		return false
	case big:
		c.toast("This table is too big to send as an attachment.", "Send a snippet instead?", "", func() {
			c := c.keeper()
			spec := snippetSpec{text: text, typ: "tsv", ch: c.ch, ts: c.ts}
			// the table leaves the field, and what is written around it stays
			if d := c.ed.Doc(); d != nil {
				if at := strings.Index(string(d.Runes), text); at >= 0 {
					from := utf8.RuneCountInString(string(d.Runes)[:at])
					d = d.Clone()
					d.Delete(from, from+utf8.RuneCountInString(text))
					spec.restore = d.Clone()
					c.ed.SetDoc(d)
					c.kept()
				}
			}
			openSnippetDialog(c, spec)
		})
		return false
	case c.att.draftTable() != nil:
		c.toast("Only 1 table can be attached to each message.", "Paste as text instead?", "warning", asText)
		return true
	}
	t := newDraftTable(tableBlock(rows))
	c.att.setTable(t)
	c.toast("Table added as an attachment.", "Undo", "", func() {
		if att := c.keeper().att; att.draftTable() == t {
			att.setTable(nil)
			asText()
		}
	})
	return true
}

// toast says text, and do is done by its link.
func (c *Composer) toast(text, link, icon string, do func()) {
	if t, ok := c.h.(interface {
		ToastRetry(parts []i18n.Part, icon string, retry func())
	}); ok {
		t.ToastRetry([]i18n.Part{{Text: i18n.L(text) + " "}, {Tag: "link", Text: i18n.L(link)}}, icon, func() { c.later(do) })
		return
	}
	c.h.Toast(text)
}

// pasteText pastes s as it is, a table or not.
func (e *Editor) pasteText(s string) {
	was := e.PasteTable
	e.PasteTable = nil
	e.pasteClip(s, "", nil)
	e.PasteTable = was
}

// layoutTable is the table's tile, in a room w wide.
func (a *attachments) layoutTable(gtx layout.Context, t *draftTable, w int) layout.Dimensions {
	th := a.h.Theme()
	pad, edge, lh := gtx.Dp(12), max(1, gtx.Dp(1)), gtx.Dp(16)
	sz := image.Pt(w, 2*(pad+edge)+2*lh)
	r := image.Rectangle{Max: sz}
	over, d := gtx.Dp(10), gtx.Dp(20)
	hovered := t.hover.Update(gtx.Source)
	area := clip.Rect(image.Rect(0, -over, w+over, sz.Y)).Push(gtx.Ops)
	t.hover.Add(gtx.Ops)
	fillRRect(gtx, r, gtx.Dp(4), th.C.Bg)
	strokeRRect(gtx, r, gtx.Dp(4), edge, th.C.Border)

	room := w - 2*(pad+edge)
	line := func(x, y, w int, weight font.Weight, col color.NRGBA, s string) int {
		if w <= 0 || s == "" {
			return 0
		}
		return offset(gtx, x, y, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Constraints{Max: image.Pt(w, lh)}
			return label(gtx, th.Shaper, textStyle{Size: 13, LineHeight: 16, Weight: weight, Color: col, MaxLines: 1}, s)
		}).Size.X
	}
	x, y := pad+edge, pad+edge
	line(x, y, room, theme.Black, th.C.Fg, i18n.L("Table"))
	n := line(x, y+lh, room, theme.Bold, th.C.Fg, t.head)
	if gap := gtx.Dp(4); t.next != "" && n > 0 && n+2*gap+edge < room {
		fillRect(gtx, image.Rect(x+n+gap, y+lh, x+n+gap+edge, y+2*lh), th.C.Border)
		line(x+n+2*gap+edge, y+lh, room-n-2*gap-edge, theme.Regular, th.C.FgMuted, t.next)
	}
	for {
		e, ok := t.open.Update(gtx.Source)
		if !ok {
			break
		}
		if e.Kind == gesture.KindClick {
			popups.ShowTable(a.h, i18n.L("Table preview"), t.raw)
		}
	}
	func() {
		defer clip.Rect(r).Push(gtx.Ops).Pop()
		t.open.Add(gtx.Ops)
		pointer.CursorPointer.Add(gtx.Ops)
	}()
	onBtn := t.remove.Hovered()
	if hovered || onBtn {
		offset(gtx, w-d+over, -over, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(image.Pt(d, d))
			return t.remove.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				fillCircle(gtx, image.Pt(d/2, d/2), d/2, th.C.Tooltip)
				ic := gtx.Dp(12)
				offset(gtx, (d-ic)/2, (d-ic)/2, func(gtx layout.Context) layout.Dimensions {
					return icons.Get("close-filled")(gtx, unit.Dp(12), th.C.TooltipText)
				})
				pointer.CursorPointer.Add(gtx.Ops)
				return layout.Dimensions{Size: image.Pt(d, d)}
			})
		})
	}
	area.Pop()
	popups.Tooltip(gtx, th, &t.tip, onBtn, sz, popups.Above, "Remove table", "")
	return layout.Dimensions{Size: sz}
}
