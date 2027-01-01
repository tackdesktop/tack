package slack

import (
	"encoding/json"
	"testing"
)

func TestUnnamed(t *testing.T) {
	a := Unnamed(json.RawMessage(`[{"blocks":[{"type":"image","block_id":"one","image_url":"u"}]}]`))
	b := Unnamed(json.RawMessage(`[{"blocks":[{"block_id":"two","type":"image","image_url":"u"}]}]`))
	c := Unnamed(json.RawMessage(`[{"blocks":[{"block_id":"two","type":"image","image_url":"v"}]}]`))
	if a != b || a == c {
		t.Errorf("%s, %s and %s", a, b, c)
	}
	if Unnamed(nil) != "" || Unnamed(json.RawMessage(`[{"type":"x","block_id":"a"}]`)) != `[{"type":"x"}]` {
		t.Error("nothing, or a block by itself")
	}
}

func TestWithin(t *testing.T) {
	for _, c := range []struct {
		part, whole string
		want        bool
	}{
		{"sim", "sim", true}, {"sim", "sim, pode ser", true}, {"sim", "acho que sim", true},
		{"sim", "simples assim", false}, {"sim", "simples assim, sim", true}, {"sim", "Sim", false},
		{"ação", "a reação", false}, {"ação", "em ação!", true}, {"é", "é", true}, {"é", "até é", true}, {"é", "até", false},
		{"", "anything", false}, {"", "", false}, {"a", "", false}, {"10", "2010", false}, {"(ok)", "foi(ok)já", true}, {"aa", "aaa aa", true}, {"a", "a:tada:", true},
	} {
		if got := Within(c.part, c.whole); got != c.want {
			t.Errorf("%q in %q: %v", c.part, c.whole, got)
		}
	}
}

func TestSaid(t *testing.T) {
	section := func(els string) string {
		return `{"type":"rich_text","block_id":"x","elements":[{"type":"rich_text_section","elements":[` + els + `]}]}`
	}
	for _, c := range []struct{ name, text, blocks, want string }{
		{"no blocks", " a  b\n", "", "a b"},
		{"none in the list", "a", "[]", "a"},
		{"not a list", "a", `{"b":1}`, "a"},
		{"in pieces", "", "[" + section(`{"type":"text","text":"a "},{"type":"text","text":"b","style":{"bold":true}},{"type":"text","text":"c"}`) + "]", "a bc"},
		{"what isn't text", "", "[" + section(`{"type":"emoji","name":"tada"},{"type":"text","text":" "},{"type":"user","user_id":"U1"},{"type":"text","text":" "},{"type":"broadcast","range":"here"},{"type":"text","text":" "},{"type":"link","url":"https://a.b/"}`) + "]", ":tada: U1 here https://a.b/"},
		{"an emoji next to a word", "", "[" + section(`{"type":"text","text":"a"},{"type":"emoji","name":"tada"}`) + "]", "a:tada:"},
		{"lines", "", `[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"a"}]},{"type":"rich_text_list","style":"bullet","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"b"}]},{"type":"rich_text_section","elements":[{"type":"text","text":"c"}]}]}]}]`, "a b c"},
		{"only an answer", "", `[{"type":"rich_text","block_id":"` + quoteID + `1.2","elements":[{"type":"rich_text_quote","elements":[{"type":"text","text":"theirs"}]}]}]`, ""},
		{"an answer", "", `[{"type":"rich_text","block_id":"` + quoteID + `1.2","elements":[{"type":"rich_text_quote","elements":[{"type":"text","text":"theirs"}]}]},` + section(`{"type":"text","text":"mine"}`) + "]", "mine"},
		{"a title", "", `[{"type":"header","text":{"type":"plain_text","text":"Um título"}},{"type":"divider"},` + section(`{"type":"text","text":"a"}`) + "]", "Um título a"},
	} {
		if got := Said(c.text, json.RawMessage(c.blocks)); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
