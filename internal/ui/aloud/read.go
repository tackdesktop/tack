package aloud

import (
	"cmp"
	"image"
	"slices"
	"strconv"
	"strings"

	"gioui.org/io/input"
	"gioui.org/io/semantic"
)

// Item is one thing a screen reader stops at.
type Item struct {
	Kind     Kind
	Name     string  // what it says, or what it does
	Help     string  // what its hint adds to that
	Value    string  // what is written in a field, or where a Slide is
	Along    float64 // and how far that is, from 0 to 1
	At       image.Rectangle
	On       bool   // a Check or a Choice: it is ticked
	Selected bool   // it is of what is open
	Off      bool   // it can't be used now
	Focused  bool   // it is the field being typed in, or what the keys are on
	ID       string // a RowOf's
	In       string // the Row it is in: its ID, or its name
}

// Kind is what an Item is.
type Kind int

const (
	Text Kind = iota
	Button
	Field
	Check  // a box, or a switch
	Choice // one of a few
	Slide  // a Slider
)

type turned struct {
	Item
	turn int
	of   *area // what it is of a row, if it is
}

// Window is what Read asks of Gio's router.
type Window interface {
	AppendSemantics([]input.SemanticNode) []input.SemanticNode
	SemanticHit(n input.SemanticNode, window image.Rectangle) (at image.Rectangle, over []input.SemanticID)
}

// Nameless, when set (tests), has Read give the buttons that have no words too.
var Nameless bool

// slimmest is how thin a button is at least: what is thinner is an edge to drag.
const slimmest = 12

// area is a place in the window that takes clicks, scrolls, or is read as one.
type area struct {
	Item
	clicks, scrolls bool
	row             bool // all that is in it is read together
	holds           bool // other areas are inside: it is a place, not a button
	line            bool // a row nobody said is one: it has buttons of its own, which say their words
	part            bool // a Part, whose name is all it says
	words, also     []string
	icon            string
	lines           []word // a row's, or a button's
	turn            int    // when it was drawn
	field           int    // its number, where things are written
	called          string // and the name it gives itself
}

type word struct {
	text string
	at   image.Rectangle
}

// Read is what is in the window, as it is read: in the order it is drawn, and a
// list from its top down.
//
// The words on a button are beside it in Gio's tree: they go to the smallest area
// that has them inside. What a press can't reach isn't there, which leaves out all
// that is under a dialog; but words that only a button covers are that button's.
func Read(w Window, size image.Point) []Item {
	tree := w.AppendSemantics(nil)
	if len(tree) == 0 {
		return nil
	}
	window := image.Rectangle{Max: size}
	type words struct {
		input.SemanticDesc
		over []input.SemanticID
		turn int
	}
	var (
		areas []*area
		all   []words
		at    = map[image.Rectangle]*area{}
		owner = map[input.SemanticID]*area{}
		said  = map[image.Rectangle]bool{} // where there is a Prose
		turn  int
	)
	var walk func(n input.SemanticNode)
	walk = func(n input.SemanticNode) {
		for _, c := range n.Children {
			turn++
			d := c.Desc
			id, isRow := strings.CutPrefix(d.Label, row)
			isOff := d.Label == off
			part, isPart := strings.CutPrefix(d.Label, press)
			of := strings.Split(d.Label, slider) // "", how far, its name and its value
			if len(of) == 4 && of[0] == "" {
				part, isPart = of[2], true
			} else {
				of = nil
			}
			if d.Gestures != 0 || d.Label != "" || d.Description != "" {
				var over []input.SemanticID
				d.Bounds, over = w.SemanticHit(c, window)
				if (d.Gestures != 0 || isRow || isOff || isPart) && !d.Bounds.Empty() && len(over) == 0 {
					a := at[d.Bounds]
					if a == nil {
						a = &area{Item: Item{Kind: Button, At: d.Bounds}, turn: turn}
						at[d.Bounds], areas = a, append(areas, a)
					}
					owner[c.ID] = a
					a.row = a.row || isRow
					if isRow {
						a.ID = cmp.Or(a.ID, id)
					}
					a.clicks = a.clicks || isOff || isPart || d.Gestures&input.ClickGesture != 0
					a.scrolls = a.scrolls || d.Gestures&input.ScrollGesture != 0
					if d.Class == semantic.Editor {
						a.Kind = Field
					}
					a.Selected = a.Selected || d.Selected
					a.Off = a.Off || isOff || d.Disabled
					if of != nil {
						a.Kind, a.Value = Slide, of[3]
						a.Along, _ = strconv.ParseFloat(of[1], 64)
					}
					if isPart && part != "" {
						a.words, a.part = []string{part}, true
					}
				}
				if strings.HasPrefix(d.Label, prose) {
					said[d.Bounds] = true
				}
				if (d.Label != "" && !isRow && !isOff && !isPart || d.Description != "") && !d.Bounds.Empty() {
					all = append(all, words{d, over, turn})
				}
			}
			walk(c)
		}
	}
	walk(tree[0])

	small := slices.Clone(areas) // the smallest first, and of two the one on top: a submenu's row over its menu's
	slices.SortFunc(small, func(a, b *area) int { return cmp.Or(cmp.Compare(much(a.At), much(b.At)), cmp.Compare(b.turn, a.turn)) })
	for i, a := range small {
		for _, b := range small[:i] {
			if b.At.In(a.At) && b.Kind != Field {
				a.holds = true
				break
			}
		}
	}
	for _, a := range areas { // a person of a list, with what can be done with them at its end
		if !a.holds || !a.clicks || a.scrolls || a.row || a.Kind == Field || said[a.At] || 2*much(a.At) > much(window) { // what is behind a dialog is as large as the window
			continue
		}
		tallest, widest := 0, 0
		for _, b := range areas {
			if b != a && b.At.In(a.At) {
				tallest, widest = max(tallest, b.At.Dy()), max(widest, b.At.Dx())
			}
		}
		if a.At.Dy() < 3*tallest && 2*widest < a.At.Dx() { // a list has rows as wide as it is
			a.row, a.line = true, true
		}
	}
	smallest := func(p image.Point, ok func(*area) bool) *area {
		for _, a := range small {
			if p.In(a.At) && ok(a) {
				return a
			}
		}
		return nil
	}
	var out []turned
	var texts []image.Rectangle
	inText := func(r image.Rectangle) bool {
		return slices.ContainsFunc(texts, func(t image.Rectangle) bool { return middle(r).In(t) })
	}
	for _, n := range all {
		if text, is := strings.CutPrefix(n.Label, field); is {
			of := strings.SplitN(text, field, 3)
			if f := smallest(middle(n.Bounds), func(a *area) bool { return a.Kind == Field }); f != nil && len(n.over) == 0 && len(of) == 3 && of[0] != "" {
				f.Focused = of[0][0] == '1'
				f.field, _ = strconv.Atoi(of[0][1:])
				f.called, f.Value = of[1], of[2]
			}
			continue
		}
		var of *area
		if len(n.over) > 0 {
			if slices.ContainsFunc(n.over, func(id input.SemanticID) bool { return owner[id] == nil || owner[id].holds }) {
				continue // it is under something
			}
			of = owner[n.over[0]]
		} else {
			of = smallest(middle(n.Bounds), func(a *area) bool { return a.clicks && !a.holds })
			if a := at[n.Bounds]; a != nil && a.clicks {
				of = a // it is told of all of it, whatever is in its middle
			}
		}
		if text, is := strings.CutPrefix(n.Label, prose); is {
			n.Label, of = text, nil
			texts = append(texts, n.Bounds)
		}
		if words, is := strings.CutPrefix(n.Label, icon); is {
			if of != nil {
				of.icon = words
			}
			continue
		}
		if text, is := strings.CutPrefix(n.Label, also); is {
			if of != nil {
				of.also = append(of.also, text)
			}
			continue
		}
		if how, is := strings.CutPrefix(n.Label, state); is && how != "" {
			if how[0] == 'f' {
				to := at[n.Bounds]
				if to == nil {
					to = of
				}
				if to == nil {
					to = smallest(middle(n.Bounds), func(a *area) bool { return a.row })
				}
				if to != nil && len(n.over) == 0 && to.Kind != Field {
					to.Focused = true
				}
			} else if of != nil {
				on := strings.HasSuffix(how, "1")
				switch how[0] {
				case 'c':
					of.Kind, of.On = Check, on
				case 'r':
					of.Kind, of.On = Choice, on
				default:
					of.Selected = on
				}
			}
			continue
		}
		n.Label = plain(n.Label) // what Gio itself labels has whatever was written in it
		r := smallest(middle(n.Bounds), func(a *area) bool { return a.row })
		if r != nil && n.Label != "" && (!r.line || of == nil || of == r) {
			r.lines = append(r.lines, word{n.Label, n.Bounds})
		}
		switch {
		case of == nil && n.Label != "" && r != nil:
		case of == nil && n.Label != "":
			out = append(out, turned{Item{Kind: Text, Name: n.Label, At: n.Bounds}, n.turn, nil})
		case of == nil:
		case n.Label == "":
			of.Help = n.Description
		case of.part:
		case !slices.Contains(of.words, n.Label):
			of.words = append(of.words, n.Label)
			if !of.row {
				of.lines = append(of.lines, word{n.Label, n.Bounds})
			}
		}
	}
	out = flowing(out)
	for _, a := range areas {
		switch {
		case a.row:
			a.words = []string{together(inOrder(a.lines))}
			if !a.clicks {
				a.Kind = Text
			}
			for _, b := range areas { // its mark is drawn last, and it is read first
				if b.At.In(a.At) {
					a.turn = min(a.turn, b.turn)
				}
			}
		case !a.clicks || a.holds && a.Kind != Field:
			continue
		default:
			if !a.part { // as they are on the screen, whatever was drawn first
				a.words = a.words[:0]
				for _, w := range inOrder(a.lines) {
					a.words = append(a.words, w.text)
				}
			}
			slices.SortStableFunc(a.words, func(x, y string) int { return cmp.Compare(count(x), count(y)) })
		}
		if a.Kind == Field && a.Help != "" { // what it is for, not what is offered in it
			a.words = nil
		}
		if a.Kind == Field { // its placeholder, whole and in the pieces it is drawn in
			long := slices.MaxFunc(append(a.words, ""), func(x, y string) int { return cmp.Compare(len(x), len(y)) })
			a.words = slices.DeleteFunc(a.words, func(s string) bool { return s != long && strings.Contains(long, s) })
		}
		if a.Name = listed(a.words); a.Name == "" {
			a.Name, a.Help = a.Help, ""
		}
		if a.Name == "" {
			a.Name = a.icon
		}
		if a.Help == a.Name {
			a.Help = ""
		}
		if a.Name != "" {
			a.Name = strings.Join(append([]string{a.Name}, a.also...), ", ")
		}
		if a.Kind == Field {
			if a.Name == "" {
				a.Name, out = beside(a.At, out)
			}
			a.Name = fields.called(a.field, cmp.Or(a.called, a.Name), a.Value == "" || a.called != "")
		}
		if a.Name != "" || a.Kind == Field || Nameless && !a.row && !inText(a.At) && min(a.At.Dx(), a.At.Dy()) >= slimmest {
			r := smallest(middle(a.At), func(r *area) bool { return r.row && r != a && a.At.In(r.At) })
			out = append(out, turned{a.Item, a.turn, r})
		}
	}
	for i, it := range out {
		if it.of != nil {
			out[i].In = cmp.Or(it.of.ID, it.of.Name)
		}
	}
	slices.SortStableFunc(out, func(a, b turned) int {
		return cmp.Or(cmp.Compare(a.turn, b.turn), cmp.Compare(much(b.At), much(a.At)))
	})

	// what is in a list is read from its top, where the list is
	first, list := map[*area]int{}, make([]*area, len(out))
	for i, it := range out {
		l := smallest(middle(it.At), func(a *area) bool { return a.scrolls && a.holds && a.At != window })
		if _, seen := first[l]; l != nil && !seen {
			first[l] = i
		}
		list[i] = l
	}
	since := func(i int) int {
		if l := list[i]; l != nil {
			return first[l]
		}
		return i
	}
	order := make([]int, len(out))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(i, j int) int {
		if a, b := list[i], list[j]; a != nil && a == b {
			x, y := out[i].At.Min, out[j].At.Min
			return cmp.Or(cmp.Compare(x.Y, y.Y), cmp.Compare(x.X, y.X), cmp.Compare(much(out[j].At), much(out[i].At)))
		}
		return cmp.Compare(since(i), since(j))
	})
	items := make([]Item, len(out))
	for i, j := range order {
		items[i] = out[j].Item
	}
	return items
}

// next reports whether b goes on with the sentence a is of: it is right after it, in
// its line.
func next(a, b image.Rectangle) bool {
	gap := b.Min.X - a.Max.X
	return middle(b).Y > a.Min.Y && middle(b).Y < a.Max.Y && gap > -4 && gap <= min(a.Dy(), b.Dy())/3
}

// listed is the words as a list. One may come with its comma, as the first names of a
// group do.
func listed(words []string) string {
	out := make([]string, len(words))
	for i, w := range words {
		if out[i] = w; i < len(words)-1 {
			out[i] = strings.TrimRight(w, ", ")
		}
	}
	return strings.Join(out, ", ")
}

// together joins a row's words: a sentence drawn word by word is one.
func together(all []word) string {
	var b strings.Builder
	for i, w := range all {
		switch {
		case i == 0:
		case next(all[i-1].at, w.at):
			b.WriteString(" ")
		case strings.HasSuffix(strings.TrimRight(all[i-1].text, " "), ","):
			b.WriteString(" ")
		default:
			b.WriteString(", ")
		}
		b.WriteString(w.text)
	}
	return b.String()
}

// flowing makes one text of those drawn word by word, its later lines as well.
func flowing(all []turned) []turned {
	var out []turned
	var last image.Rectangle // the word before
	pieces := 0
	for _, t := range all {
		if n := len(out); n > 0 {
			of := &out[n-1]
			wraps := pieces > 1 && t.At.Min.X <= of.At.Min.X+4 && t.At.Min.Y >= last.Max.Y-4 && t.At.Min.Y < last.Max.Y+last.Dy()/2
			if next(last, t.At) || wraps {
				of.Name += " " + t.Name
				of.At = of.At.Union(t.At)
				last = t.At
				pieces++
				continue
			}
		}
		out = append(out, t)
		last, pieces = t.At, 1
	}
	return out
}

// inOrder is a row's words line by line.
func inOrder(all []word) []word {
	slices.SortStableFunc(all, func(a, b word) int { return cmp.Compare(a.at.Min.Y, b.at.Min.Y) })
	for from := 0; from < len(all); {
		to := from + 1
		for to < len(all) && all[to].at.Min.Y < middle(all[from].at).Y {
			to++
		}
		slices.SortStableFunc(all[from:to], func(a, b word) int { return cmp.Compare(a.at.Min.X, b.at.Min.X) })
		from = to
	}
	return all
}

// beside is the name of a field that has none: its placeholder, drawn where its
// text would start, which isn't another thing to read then, or else the words right
// above it.
func beside(f image.Rectangle, texts []turned) (string, []turned) {
	best, far := "", 40
	for i, t := range texts {
		if t.Kind != Text {
			continue
		}
		if middle(t.At).In(image.Rect(f.Min.X-4, f.Min.Y-4, f.Min.X+t.At.Dx(), f.Max.Y+4)) {
			return t.Name, slices.Delete(texts, i, i+1)
		}
		if d := f.Min.Y - t.At.Max.Y; d >= 0 && d < far && t.At.Min.X <= f.Min.X && f.Min.X-t.At.Min.X < 60 {
			best, far = t.Name, d
		}
	}
	return best, texts
}

func middle(r image.Rectangle) image.Point { return r.Min.Add(r.Max).Div(2) }

func much(r image.Rectangle) int { return r.Dx() * r.Dy() }

// count puts a button's number after its words: "DMs, 2".
func count(s string) int {
	if strings.Trim(s, "0123456789+") == "" {
		return 1
	}
	return 0
}
