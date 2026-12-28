package composer

import (
	"testing"

	"gioui.org/io/key"
)

// deadKeys types as a Mac's window hands over a layout with dead keys: the
// accent as marked text (gio_setMarkedText: the edit, the composition, the
// selection), then what it makes with the next key (gio_insertText).
type deadKeys struct {
	*fmtRig
	sel bool // the marked text comes selected, not with the caret after it
}

// mark is one accent key; it reports whether the composition is still open
// once the editor drew, which the window ends when the editor's text isn't
// what it handed over (shouldCancelComposition).
func (g deadKeys) mark(s string) (key.Range, bool) {
	a, b := g.c.ed.Selection()
	lo, hi := min(a, b), max(a, b)
	n := lo + len([]rune(s))
	sel := key.Range{Start: n, End: n}
	if g.sel {
		sel.Start = lo
	}
	g.r.Queue(key.EditEvent{Range: key.Range{Start: lo, End: hi}, Text: s}, key.CompositionEvent{Start: lo, End: n}, key.SelectionEvent(sel))
	g.settle()
	got := []rune(g.c.ed.doc.Text())
	return key.Range{Start: lo, End: n}, len(got) >= n && string(got[lo:n]) == s && g.r.EditorState().Selection.Range == sel
}

func (g deadKeys) insert(r key.Range, s string) {
	n := r.Start + len([]rune(s))
	g.r.Queue(key.EditEvent{Range: r, Text: s}, key.CompositionEvent{Start: -1, End: -1}, key.SelectionEvent{Start: n, End: n})
	g.settle()
}

// The accents of a layout with dead keys, with smart quotes and live
// markdown on: ' is a dead key of Brazilian - Pro and US International, and
// was made a curly quote before its letter came, as ` and ~ could close code
// and strike.
func TestDeadKeys(t *testing.T) {
	for _, sel := range []bool{false, true} {
		for _, c := range []struct{ before, accent, makes, want string }{
			{"", "'", "é", "é"},
			{"caf", "'", "é", "café"},
			{"voc", "^", "ê", "você"},
			{"n", "~", "ã", "nã"},
			{"~n", "~", "ã", "~nã"},
			{"`a", "`", "à", "`aà"},
			{"", "\"", "ü", "ü"},
			{"a", "´", "í", "aí"},
			{"come", "'", "ç", "começ"},
			{"d", "'", "'", "d’"}, // the accent and Space: the quote itself
			{"", "\"", "\"", "“"},
		} {
			g := deadKeys{newFmtRig(t, 600, false), sel}
			g.c.ed.smart = true
			for _, r := range c.before {
				g.typeRune(string(r))
			}
			r, open := g.mark(c.accent)
			if !open {
				t.Errorf("%q then %q: the window ends the composition, with %q", c.before, c.accent, g.c.ed.doc.Text())
				continue
			}
			g.insert(r, c.makes)
			if got := g.c.ed.doc.Text(); got != c.want {
				t.Errorf("%q, %q, %q: got %q, want %q", c.before, c.accent, c.makes, got, c.want)
			}
			if a, b := g.c.ed.Selection(); a != b || a != len([]rune(c.want)) {
				t.Errorf("%q: the caret is at %d,%d", c.want, a, b)
			}
		}
	}
}

// Undo after an accented letter takes no bare accent back.
func TestDeadKeyUndo(t *testing.T) {
	g := deadKeys{newFmtRig(t, 600, false), true}
	g.c.ed.smart = true
	r, _ := g.mark("'")
	g.insert(r, "é")
	g.c.ed.Undo()
	if got := g.c.ed.doc.Text(); got != "" {
		t.Fatalf("undo left %q", got)
	}
}
