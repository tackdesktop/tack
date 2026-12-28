package ui

import "testing"

// Backspace at the end of a sign-in field: nothing was inserted, and the app
// closed looking past the text's end.
func TestInsertedSpan(t *testing.T) {
	for _, c := range []struct{ prev, cur, want string }{
		{"contoso", "contos", ""},
		{"contoso", "", ""},
		{"ação", "açã", ""},
		{"ação", "aç", ""},
		{"", "contoso", "contoso"},
		{"con", "contoso", "toso"},
		{"cone", "conté", "té"},
		{"coso", "contoso", "nto"},
		{"contoso", "coso", ""},
		{"é", "è", "è"},
	} {
		if got := insertedSpan(c.prev, c.cur); got != c.want {
			t.Errorf("%q to %q: %q, want %q", c.prev, c.cur, got, c.want)
		}
	}
}
