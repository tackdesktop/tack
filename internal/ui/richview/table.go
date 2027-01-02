package richview

// A table block: Slack's Table and its TablePreview (boot-shared Yf8y, BaseTable DkKI).
//
//   - A cell is one line (white-space: nowrap) unless its column's is_wrapped says
//     otherwise, and a table wider than the message scrolls sideways
//     (.tableContainerHorizontalOverflow: overflow-x auto). Columns that wrap share what
//     is left as a browser shares it: none narrower than its longest word. (One that has to
//     scroll gives them more, where a browser wouldn't: a sentence isn't a word a line.)
//   - With more than ten rows a message has the first ten under a fade, and a press
//     anywhere on them opens all of it. The pointer over them shows "Open full table".
//   - The pointer over a table shows its actions, 12px in from the message's top right:
//     Download table and Copy table, which take all its rows.
//
// One that scrolls or opens is laid out in a view of its own, drawn in its place. Its text
// is the message's all the same, and the selection goes through it.
//
// Left out: the pill's slide (it shows at once), and the scroller as a stop for Tab.

import (
	"image"
	"image/color"
	"io"
	"slices"
	"strconv"
	"strings"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/gesture"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"github.com/some-du6e/clack/internal/richtext"
)

const (
	tablePreviewRows = 10  // TablePreview's
	tableCellMost    = 400 // Dp: what a wrapped column asks for at most
	tableCellEase    = 200 // Dp: and what it has in a table that scrolls all the same
)

// tableSlot is a table in a view of its own.
type tableSlot struct {
	r      image.Rectangle // what shows of it
	at     image.Rectangle // its container: as wide as the message
	st     *carouselState  // its view, and how far it is scrolled
	p0, p1 int32           // its text in the message's
	more   bool            // it has rows that don't show
}

func (l *lay) table(b *richtext.Block, x, y, w int) int {
	rows := b.Rows
	more := b.Kit && !b.Whole && !l.opts.FillBlocks && len(rows) > tablePreviewRows
	if more {
		rows = rows[:tablePreviewRows]
	}
	if t := l.opts.inTable; t != nil {
		return l.tableGrid(b, rows, t.px, more, x, y)
	}
	cols, tw := l.columnsOf(b, rows, w)
	if len(cols) == 0 {
		return 0
	}
	h := 0
	if more || tw > w {
		h = l.tableView(b, cols, more, x, y, w, tw)
	} else {
		h = l.tableGrid(b, rows, cols, false, x, y)
	}
	if !b.Kit || b.Whole || l.opts.HoverCard || l.opts.Canvas {
		return h
	}
	at := image.Rect(x, y, x+w, y+h)
	ctl := &TableControl{Block: b, st: &tableState{sortCol: -1}}
	if more {
		tg := l.d.addTarget(target{kind: tDataTable, id: "table", table: ctl, says: nsBlockKit.T("Open full table")})
		l.d.hits = append(l.d.hits, hit{r: at, t: tg})
	}
	l.d.bars = append(l.d.bars, fileBar{card: at, table: ctl, inset: 12, group: true, btns: []barBtn{
		{cact: "download", icon: "download", tip: nsBlockKit.T("Download table"), w: 32, h: 32},
		{cact: "copy", icon: "copy", tip: nsBlockKit.T("Copy table"), w: 32, h: 32, right: true},
	}})
	return h
}

// tableColumns are how wide a table's columns are.
type tableColumns struct{ px []int }

// columnsOf is how wide each column is, its padding with it, in w, and the whole table.
func (l *lay) columnsOf(b *richtext.Block, rows [][][]richtext.Span, w int) (cols []int, tw int) {
	n := 0
	for _, r := range rows {
		n = max(n, len(r))
	}
	if n == 0 {
		return nil, 0
	}
	// laid out aside, for their widths
	m := *l
	m.d, m.items, m.decos, m.css = &display{comps: slices.Clone(l.d.comps)}, nil, nil, nil
	pad, bw := 2*l.dp(12), l.dp(1)
	most, least := make([]int, n), make([]int, n)
	for ri, r := range rows {
		for ci, cell := range r {
			if len(cell) == 0 {
				continue
			}
			fs := l.bodyStyle()
			if ri == 0 {
				fs.face.Weight = font.Bold
			}
			m.items, m.decos = m.items[:0], m.decos[:0]
			m.addSpans(cell, &fs)
			all := naturalWidth(m.items)
			one := all
			if !b.Kit || ci < len(b.ColWrap) && b.ColWrap[ci] {
				all = min(all, l.dp(tableCellMost))
				one = min(all, longestRun(m.items))
			}
			most[ci], least[ci] = max(most[ci], all), max(least[ci], one)
		}
	}
	wide, narrow := 0, 0
	for i := range n {
		most[i], least[i] = most[i]+pad, least[i]+pad
		wide, narrow = wide+most[i], narrow+least[i]
	}
	edges := bw * (n + 1)
	room := w - edges - narrow
	if room < 0 { // it scrolls: no column need be as narrow as its longest word
		for i := range least {
			least[i] = max(least[i], min(most[i], l.dp(tableCellEase)+pad))
		}
	}
	cols = most
	if wide > w-edges {
		for i := range cols {
			extra := 0
			if room > 0 {
				extra = (most[i] - least[i]) * room / (wide - narrow)
			}
			cols[i] = least[i] + extra
		}
	}
	tw = edges
	for _, c := range cols {
		tw += c
	}
	return cols, tw
}

// longestRun is the widest of what has no break in it: a column narrower cuts a word.
func longestRun(items []item) int {
	var most, run float32
	for i := range items {
		it := &items[i]
		switch {
		case it.kind == itSpace || it.kind == itBreak && it.br != richtext.BrNone:
			run = 0
			continue
		case it.kind == itBreak:
			continue
		}
		run += it.w
		if most = max(most, run); it.brk {
			run = 0
		}
	}
	return int(most + 0.999)
}

// tableGrid lays out a table: a rounded bordered grid, its first row in bold, each column
// aligned as it asks. A Block Kit table (Kit) is Slack's BaseTable: cells padding 2px 12px 0
// and at least 28px tall (border included), 1px otl-ter borders, 4px outer radius. more: the
// fade over its end, 40px to the background.
func (l *lay) tableGrid(b *richtext.Block, rows [][][]richtext.Span, cols []int, more bool, x, y int) int {
	p := &l.st.Palette
	ncol := len(cols)
	padX, padT, padB, radius, minRow := l.dp(12), l.dp(8), l.dp(8), l.dp(8), 0
	if b.Kit {
		padT, padB, radius, minRow = l.dp(2), 0, l.dp(4), l.dp(27)
	}
	bw := l.dp(1)
	tw := bw * (ncol + 1)
	for _, c := range cols {
		tw += c
	}
	bi := len(l.d.boxes)
	l.d.boxes = append(l.d.boxes, box{kind: bBorder, fill: p.Panel, stroke: p.Border, bw: bw, radius: radius, target: -1})
	cy := y + bw
	for ri, r := range rows {
		if ri > 0 {
			l.d.boxes = append(l.d.boxes, box{kind: bFill, r: image.Rect(x+bw, cy, x+tw-bw, cy+bw), fill: p.Border, target: -1})
			cy += bw
		}
		rowH := 0
		cx := x + bw
		for ci := 0; ci < ncol; ci++ {
			if ci > 0 {
				cx += bw
			}
			cw := cols[ci]
			if ci < len(r) && len(r[ci]) > 0 {
				fs := l.bodyStyle()
				if ri == 0 {
					fs.face.Weight = font.Bold
				}
				if ci > 0 {
					l.plainAdd("\t")
				}
				f0, b0, h0 := len(l.d.frags), len(l.d.boxes), len(l.d.hits)
				l.addSpans(r[ci], &fs)
				h, wd := l.flow(cx+padX, cy+padT, cw-2*padX, &fs)
				align := ""
				if ci < len(b.ColAlign) {
					align = b.ColAlign[ci]
				}
				if dx := cw - 2*padX - wd; dx > 0 && (align == "right" || align == "center") {
					if align == "center" {
						dx /= 2
					}
					l.shift(f0, b0, h0, dx)
				}
				rowH = max(rowH, h)
			}
			cx += cw
		}
		rowH = max(max(rowH, l.dp(l.st.LineHeight))+padT+padB, minRow)
		// column separators for this row
		sx := x + bw
		for ci := 0; ci < ncol-1; ci++ {
			sx += cols[ci]
			l.d.boxes = append(l.d.boxes, box{kind: bFill, r: image.Rect(sx, cy, sx+bw, cy+rowH), fill: p.Border, target: -1})
			sx += bw
		}
		cy += rowH
		l.plainAdd("\n")
	}
	cy += bw
	l.d.boxes[bi].r = image.Rect(x, y, x+tw, cy)
	if more {
		// linear-gradient(to top, background, transparent 40px) in bands
		const n = 10
		fh := l.dp(40)
		for i := 0; i < n; i++ {
			c := p.Panel
			c.A = uint8(255 * (float32(i) + 0.5) / n)
			r := image.Rect(x, cy-fh+fh*i/n, x+tw, cy-fh+fh*(i+1)/n)
			l.d.boxes = append(l.d.boxes, box{kind: bFill, r: r, fill: c, target: -1, layer: 1})
		}
	}
	return cy - y
}

// tableView lays out a table that scrolls, or that opens whole, in a view of its own.
func (l *lay) tableView(b *richtext.Block, cols []int, more bool, x, y, w, tw int) int {
	key := "table " + b.BlockID
	if b.BlockID == "" {
		key = "#table " + strconv.Itoa(len(l.d.tables))
	}
	c := l.carousels[key]
	if c == nil {
		c = &carouselState{}
		if l.carousels != nil {
			l.carousels[key] = c
		}
	}
	o := l.opts
	o.NoOuterMargins, o.CardHeight, o.MaxWidth = true, 0, 0
	o.Edited, o.EditedTS, o.EditedBy = false, "", ""
	o.Stopped, o.StoppedBy = false, ""
	o.MaxLines, o.Truncate = 0, false
	o.inTable = &tableColumns{cols}
	if len(c.cards) != 1 || c.src[0] != b {
		c.cards, c.src = []*View{New(richtext.Doc{Blocks: []richtext.Block{*b}}, o)}, []*richtext.Block{b}
	}
	v := c.cards[0]
	v.opts = o
	v.External = true // the selection is the message's
	v.relayout(l.st, tw, l.scale, l.spx)
	c.cardW, c.contentW, c.viewW = tw, tw, min(w, tw)
	if more { // overflow: hidden
		c.contentW = c.viewW
	}
	c.clampScroll()
	p0, p1 := l.plainAdd(string(v.d.plain))
	h := v.d.size.Y
	l.d.tables = append(l.d.tables, tableSlot{r: image.Rect(x, y, x+c.viewW, y+h), at: image.Rect(x, y, x+w, y+h), st: c, p0: p0, p1: p1, more: more})
	return h
}

// tableAt is the table in a view of its own beside p, and p in that view.
func (v *View) tableAt(p f32.Point) (*tableSlot, f32.Point) {
	for i := range v.d.tables {
		if s := &v.d.tables[i]; int(p.Y) >= s.r.Min.Y && int(p.Y) < s.r.Max.Y {
			return s, p.Sub(f32.Pt(float32(s.r.Min.X)-s.scrolled(), float32(s.r.Min.Y)))
		}
	}
	return nil, p
}

// tableUnder is the view of the table that p is on, and p in it: nil where none shows.
func (v *View) tableUnder(p f32.Point) (*View, f32.Point) {
	s, q := v.tableAt(p)
	if s == nil || !image.Pt(int(p.X), int(p.Y)).In(s.r) {
		return nil, p
	}
	return s.st.cards[0], q
}

// scrolled is how far, in whole pixels, as it is drawn.
func (s *tableSlot) scrolled() float32 { return float32(int(s.st.scroll + 0.5)) }

// drawTables draws the tables that are in a view of their own, and takes their scroll.
func (v *View) drawTables(gtx layout.Context, st *Style, h Handler) {
	a, b := v.selRange()
	for i := range v.d.tables {
		s := &v.d.tables[i]
		c, t := s.st, s.st.cards[0]
		if t.selA, t.selB = max(a, s.p0)-s.p0, min(b, s.p1)-s.p0; t.selB <= t.selA {
			t.selA, t.selB = 0, 0
		}
		if !s.more {
			c.wheel(gtx)
		}
		over := v.hovering && image.Pt(int(v.ptr.X), int(v.ptr.Y)).In(s.at)
		cl := clip.Rect(s.r).Push(gtx.Ops)
		if !s.more {
			c.takesWheel(gtx)
		}
		org := image.Pt(s.r.Min.X-int(s.scrolled()), s.r.Min.Y)
		off := op.Offset(org).Push(gtx.Ops)
		g := gtx
		g.Constraints = layout.Exact(image.Pt(c.cardW, s.r.Dy()))
		t.Origin = v.Origin.Add(org)
		if s.more {
			t.Layout(g, st, nil)
		} else {
			t.Layout(g, st, h)
		}
		off.Pop()
		cl.Pop()
		if s.more { // a press anywhere opens it, and not what is under the pointer
			cl := clip.Rect(s.at).Push(gtx.Ops)
			pointer.CursorPointer.Add(gtx.Ops)
			cl.Pop()
			if over {
				v.tablePill(gtx, st, s.at)
			}
			continue
		}
		v.tableBar(gtx, st, s, over)
	}
}

// tableBar is the scroll bar of a table wider than the message, which is there while the
// pointer is over it, and can be dragged.
func (v *View) tableBar(gtx layout.Context, st *Style, s *tableSlot, over bool) {
	c := s.st
	most := c.maxScroll()
	if most <= 0 {
		return
	}
	in, thick := v.px(2), v.px(6)
	long := float32(s.r.Dx() - 2*in)
	thumb := max(long*float32(c.viewW)/float32(c.contentW), float32(v.px(32)))
	for {
		e, ok := c.bar.Update(gtx.Metric, gtx.Source, gesture.Horizontal)
		if !ok {
			break
		}
		switch e.Kind {
		case pointer.Press:
			c.grab, c.on = e.Position.X-c.scroll/most*(long-thumb), false
		case pointer.Drag:
			if long > thumb {
				c.scroll = (e.Position.X - c.grab) / (long - thumb) * most
				c.clampScroll()
				gtx.Execute(op.InvalidateCmd{})
			}
		}
	}
	if !over && !c.bar.Dragging() {
		return
	}
	track := image.Rect(s.r.Min.X+in, s.r.Max.Y-in-thick, s.r.Max.X-in, s.r.Max.Y-in)
	x := track.Min.X + int(c.scroll/most*(long-thumb)+0.5)
	r := image.Rect(x, track.Min.Y, x+int(thumb), track.Max.Y)
	ink := st.Palette.Text // the lists' bar: the text's colour at .52
	ink.A = 133
	paint.FillShape(gtx.Ops, Over(ink, st.Palette.Panel), clip.UniformRRect(r, thick/2).Op(gtx.Ops))
	off := op.Offset(track.Min).Push(gtx.Ops)
	cl := clip.Rect{Max: track.Size()}.Push(gtx.Ops)
	pointer.CursorDefault.Add(gtx.Ops)
	c.bar.Add(gtx.Ops)
	cl.Pop()
	off.Pop()
}

// tablePill is ViewTablePill, in the middle of r.
func (v *View) tablePill(gtx layout.Context, st *Style, r image.Rectangle) {
	l := lay{st: st, d: &v.d, scale: v.laidPx, spx: v.laidSp}
	k := l.faceFor(font.Font{Typeface: st.Face}, l.sp(13), 0)
	text := st.word(k, nsBlockKit.T("Open full table"))
	lead, gap, tail, h, icon := l.dp(8), l.dp(4), l.dp(12), l.dp(24), l.dp(13)
	w := lead + icon + gap + int(text.adv+0.999) + tail
	at := image.Rectangle{Min: r.Min.Add(image.Pt((r.Dx()-w)/2, (r.Dy()-h)/2))}
	at.Max = at.Min.Add(image.Pt(w, h))
	ink := l.tok("content-inv-pry")
	paint.FillShape(gtx.Ops, color.NRGBA{0x61, 0x60, 0x61, 0xff}, clip.UniformRRect(at, h/2).Op(gtx.Ops))
	v.barIcon(gtx, "expand", image.Rect(at.Min.X+lead, at.Min.Y, at.Min.X+lead+icon, at.Max.Y), 13, ink)
	bm := st.spaceOf(k)
	base := at.Min.Y + int((float32(h)-(bm.asc+bm.desc))/2+bm.asc+0.5)
	off := op.Offset(image.Pt(at.Min.X+lead+icon+gap, base)).Push(gtx.Ops)
	glyphs, _ := st.pathOf(text, true)
	cl := clip.Outline{Path: glyphs}.Op().Push(gtx.Ops)
	paint.ColorOp{Color: ink}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	cl.Pop()
	off.Pop()
}

// copyTable is Copy table: all its rows, as the rows of a sheet.
func copyTable(gtx layout.Context, b *richtext.Block) {
	gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(b.TSV()))})
}

// takesWheel is where the wheel moves it: the clip it is called in.
func (c *carouselState) takesWheel(gtx layout.Context) {
	func() {
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, &c.obs)
	}()
	event.Op(gtx.Ops, c)
}
