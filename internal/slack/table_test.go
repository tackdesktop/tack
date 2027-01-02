package slack

import (
	"encoding/json"
	"testing"
)

// The words of a message change, and what goes with them stays where it was.
func TestWithText(t *testing.T) {
	const quote, table, old, now = `{"type":"rich_text","block_id":"` + quoteID + `1.2"}`, `{"type":"table","rows":[[]]}`, `{"type":"rich_text","elements":["old"]}`, `{"type":"rich_text","elements":["new"]}`
	for _, c := range []struct{ name, was, text, want string }{
		{"only words", `[` + old + `]`, `[` + now + `]`, `[` + now + `]`},
		{"with a table", `[` + old + `,` + table + `]`, `[` + now + `]`, `[` + now + `,` + table + `]`},
		{"only a table", `[` + table + `]`, `[` + now + `]`, `[` + now + `,` + table + `]`},
		{"the words go", `[` + quote + `,` + old + `,` + table + `]`, ``, `[` + quote + `,` + table + `]`},
		{"the answer to another", `[` + quote + `,` + old + `]`, `[` + now + `]`, `[` + quote + `,` + now + `]`},
		{"nothing", ``, ``, `[]`},
	} {
		if got := string(WithText(json.RawMessage(c.was), json.RawMessage(c.text))); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}
