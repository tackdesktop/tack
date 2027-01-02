package richview

// Text that runs from right to left (Hebrew, Arabic). Slack's messages are dir="auto": the
// first letter says which way a paragraph runs, one that runs from the right is against the
// right edge, and a line with both is set by the Unicode bidirectional algorithm. A flow
// places its words as if all ran from the left; the lines with any that don't are set again
// here, a word at a time. Within a word the shaper does it.
//
// Left out: a list's markers and a quote's bar, which stay at the left.

import (
	"slices"

	"gioui.org/io/system"
	"gioui.org/text"
	"golang.org/x/text/unicode/bidi"
)

type way uint8

const (
	wayNone   way = iota // punctuation, pictures, spaces
	wayLeft              // from the left
	wayRight             // from the right
	wayNumber            // from the left, in whatever it is in
)

// wayOf is how s runs: as its first letter does.
func wayOf(s string) way {
	w := wayNone
	for i := 0; i < len(s); {
		if c := s[i]; c < 0x80 { // no table for these
			switch {
			case c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
				return wayLeft
			case c >= '0' && c <= '9':
				w = wayNumber
			}
			i++
			continue
		}
		p, n := bidi.LookupString(s[i:])
		switch p.Class() {
		case bidi.L:
			return wayLeft
		case bidi.R, bidi.AL:
			if r := []rune(s[i : i+n])[0]; r != 0x200f && r != 0x061c { // a mark is no letter
				return wayRight
			}
		case bidi.AN:
			w = wayNumber
		}
		i += max(n, 1)
	}
	return w
}

// bidiCell is a word, or what is between two.
type bidiCell struct {
	x, w  float32
	frag  int // -1: between
	way   way
	level int
	at    float32 // where it goes
}

// bidiLines sets the lines from first on whose words don't all run from the left. right:
// a paragraph that runs from the right goes against the right of its room.
func (l *lay) bidiLines(first int, x0, room float32, right bool, runs ...[]placedRun) {
	d := l.d
	any, base := false, wayNone
	for li := first; li < len(d.lines); li++ {
		for fi := d.lines[li].f0; fi < d.lines[li].f1; fi++ {
			f := &d.frags[fi]
			if f.kind != fText || f.sh == nil {
				continue
			}
			any = any || f.sh.fromRight
			if w := wayOf(f.sh.str); base == wayNone && w != wayNumber {
				base = w
			}
		}
	}
	if !any {
		return
	}
	b := 0
	if base == wayRight {
		b = 1
	}
	for li := first; li < len(d.lines); li++ {
		l.bidiLine(li, b, x0, room, right && b == 1, runs)
	}
}

func (l *lay) bidiLine(li, base int, x0, room float32, right bool, runs [][]placedRun) {
	d := l.d
	ln := &d.lines[li]
	if ln.f1 <= ln.f0 {
		return
	}
	ln.bidi = true
	var cells []bidiCell
	x := d.frags[ln.f0].x
	start := x
	for _, rs := range runs { // what is before the first word
		for i := range rs {
			if rs[i].line == li {
				start = min(start, rs[i].x)
			}
		}
	}
	if start < x {
		cells = append(cells, bidiCell{x: start, w: x - start, frag: -1})
	}
	for fi := ln.f0; fi < ln.f1; fi++ {
		f := &d.frags[fi]
		if f.x > x {
			cells = append(cells, bidiCell{x: x, w: f.x - x, frag: -1})
		}
		c := bidiCell{x: f.x, w: f.w, frag: fi}
		if f.kind == fText && f.sh != nil {
			c.way = wayOf(f.sh.str)
			if base == 1 && c.way != wayLeft && f.sh.key.size != 0 { // its punctuation is on the other side
				k := f.sh.key
				k.fromRight = true
				f.sh = l.st.word(k, f.sh.str)
			}
		}
		cells = append(cells, c)
		x = f.x + f.w
	}
	end := x
	for _, rs := range runs { // and after the last
		for i := range rs {
			if rs[i].line == li {
				end = max(end, rs[i].x+rs[i].w)
			}
		}
	}
	if end > x {
		cells = append(cells, bidiCell{x: x, w: end - x, frag: -1})
	}

	bidiLevels(cells, base)
	order := bidiOrder(cells)
	at := start
	if right {
		at = x0 + room - (end - start)
	}
	for _, i := range order {
		cells[i].at = at
		at += cells[i].w
	}
	for i := range cells {
		if c := &cells[i]; c.frag >= 0 {
			f := &d.frags[c.frag]
			if f.x = c.at; c.level%2 == 1 { // the line under it went on past its right
				f.ulT, f.ulU = 0, 0
			}
		}
	}
	for _, rs := range runs {
		for i := range rs {
			r := &rs[i]
			if r.line != li {
				continue
			}
			mid := r.x + r.w/2
			for j := range cells {
				c := &cells[j]
				if mid < c.x || mid > c.x+c.w {
					continue
				}
				if c.frag < 0 && c.level%2 == 1 {
					r.x = c.at + c.x + c.w - r.x - r.w
				} else {
					r.x += c.at - c.x
				}
				break
			}
		}
	}
}

// bidiLevels says how deep each is: one that runs from the right is at an odd level, and
// what has no way of its own goes with those at its sides, or with the paragraph.
func bidiLevels(cells []bidiCell, base int) {
	own := wayLeft
	if base == 1 {
		own = wayRight
	}
	last := own
	for i := range cells {
		switch c := &cells[i]; c.way {
		case wayLeft, wayRight:
			last = c.way
		case wayNumber:
			if last == wayLeft {
				c.way = wayLeft
			}
		}
	}
	side := func(w way) way {
		if w == wayNumber {
			return wayRight
		}
		return w
	}
	for i := 0; i < len(cells); i++ {
		if cells[i].way != wayNone {
			continue
		}
		j := i
		for j < len(cells) && cells[j].way == wayNone {
			j++
		}
		before, after := own, own
		if i > 0 {
			before = side(cells[i-1].way)
		}
		if j < len(cells) {
			after = side(cells[j].way)
		}
		w := own
		if before == after {
			w = before
		}
		for ; i < j; i++ {
			cells[i].way = w
		}
		i--
	}
	for i := range cells {
		c := &cells[i]
		switch {
		case base == 0 && c.way == wayRight:
			c.level = 1
		case base == 0 && c.way == wayNumber:
			c.level = 2
		case base == 1 && c.way == wayRight:
			c.level = 1
		case base == 1:
			c.level = 2
		default:
			c.level = 0
		}
	}
}

// bidiOrder is the cells from left to right.
func bidiOrder(cells []bidiCell) []int {
	order := make([]int, len(cells))
	most := 0
	for i := range cells {
		order[i], most = i, max(most, cells[i].level)
	}
	for lv := most; lv > 0; lv-- {
		for i := 0; i < len(order); i++ {
			j := i
			for j < len(order) && cells[order[j]].level >= lv {
				j++
			}
			for a, b := i, j-1; a < b; a, b = a+1, b-1 {
				order[a], order[b] = order[b], order[a]
			}
			if j > i {
				i = j
			}
		}
	}
	return order
}

// locale is the way a word's paragraph runs, for its shaper.
func (k faceKey) locale() system.Locale {
	if k.fromRight {
		return system.Locale{Direction: system.RTL}
	}
	return system.Locale{}
}

// alignment keeps a word against the left of the room it is shaped in.
func (k faceKey) alignment() text.Alignment {
	if k.fromRight {
		return text.End
	}
	return text.Start
}

// bidiOffsetAt is offsetAt on a line whose words aren't all in the order they are read.
func (v *View) bidiOffsetAt(ln lineInfo, x float32) int32 {
	var near *frag
	far := float32(0)
	for fi := ln.f0; fi < ln.f1; fi++ {
		f := &v.d.frags[fi]
		if f.p0 < 0 {
			continue
		}
		if off := max(f.x-x, x-f.x-f.w, 0); near == nil || off < far {
			near, far = f, off
		}
	}
	switch {
	case near == nil:
		return 0
	case near.kind == fText && near.sh != nil:
		r := near.sh.runeAt(x - near.x)
		return min(near.p1, near.p0+int32(bytesForRunes(near.sh.str, r)))
	case x < near.x+near.w/2:
		return near.p0
	}
	return near.p1
}

// fromLeft is the word's glyphs for drawing, which starts where the first of them is.
func (w *shaped) fromLeft() []text.Glyph {
	if len(w.glyphs) == 0 || w.glyphs[0].X == 0 {
		return w.glyphs
	}
	gs := slices.Clone(w.glyphs)
	slices.SortStableFunc(gs, func(a, b text.Glyph) int { return int(a.X - b.X) })
	return gs
}
