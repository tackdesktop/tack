package teams

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/some-du6e/clack/internal/slack"
)

// cardOf is the attachment of an Adaptive Card with this body.
func cardOf(t *testing.T, body string) (a slack.Attachment, blocks []obj) {
	t.Helper()
	card := `{"type":"AdaptiveCard","body":[` + body + `]}`
	if !json.Valid([]byte(card)) {
		t.Fatalf("the card isn't JSON: %s", card)
	}
	list, _ := json.Marshal([]obj{{"contentType": "application/vnd.microsoft.card.adaptive", "content": json.RawMessage(card)}})
	as := cards(rawMessage{Properties: map[string]json.RawMessage{"cards": list}})
	if len(as) != 1 {
		t.Fatalf("%d cards", len(as))
	}
	if err := json.Unmarshal(as[0].Blocks, &blocks); err != nil {
		t.Fatal(err)
	}
	return as[0], blocks
}

// cellsOf are a table's cells as text, with *…* what is bold and [name](url) the links.
func cellsOf(t *testing.T, b obj) (rows []string) {
	t.Helper()
	if b["type"] != "table" {
		t.Fatalf("a %v, and not a table: %v", b["type"], b)
	}
	for _, r := range b["rows"].([]any) {
		var cells []string
		for _, c := range r.([]any) {
			var s strings.Builder
			secs, _ := c.(map[string]any)["elements"].([]any)
			for _, sec := range secs {
				for _, e := range sec.(map[string]any)["elements"].([]any) {
					e := e.(map[string]any)
					text := e["text"].(string)
					if st, _ := e["style"].(map[string]any); st["bold"] == true {
						text = "*" + text + "*"
					}
					if e["type"] == "link" {
						text = "[" + text + "](" + e["url"].(string) + ")"
					}
					s.WriteString(text)
				}
			}
			cells = append(cells, s.String())
		}
		rows = append(rows, strings.Join(cells, " | "))
	}
	return rows
}

// A card's table is a table, with its first row as its heading, its links and its alignment.
func TestCardTable(t *testing.T) {
	cell := func(s string) string { return `{"type":"TableCell","items":[{"type":"TextBlock","text":"` + s + `"}]}` }
	row := func(cells ...string) string {
		for i := range cells {
			cells[i] = cell(cells[i])
		}
		return `{"type":"TableRow","cells":[` + strings.Join(cells, ",") + `]}`
	}
	a, bs := cardOf(t, `{"type":"TextBlock","text":"Resumo","weight":"bolder"},
		{"type":"Table","columns":[{"width":2},{"width":1,"horizontalCellContentAlignment":"right"}],"rows":[`+
		row("Serviço", "Erros")+`,`+row("[pedidos](https://x.example/p?a=1&b=2)", "**12** & mais")+`,`+row("carrinho")+`]}`)
	if len(bs) != 2 {
		t.Fatalf("%d blocks: %v", len(bs), bs)
	}
	want := []string{"*Serviço* | *Erros*", "[pedidos](https://x.example/p?a=1&b=2) | *12* & mais", "carrinho | "}
	if got := cellsOf(t, bs[1]); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("the table is %q, want %q", got, want)
	}
	cols := bs[1]["column_settings"].([]any)
	if len(cols) != 2 || cols[0].(map[string]any)["align"] != "left" || cols[1].(map[string]any)["align"] != "right" {
		t.Errorf("its columns are %v", cols)
	}
	if !strings.Contains(a.Text, "Serviço  |  Erros") { // what the search and a notification have
		t.Errorf("as text it is %q", a.Text)
	}

	_, bs = cardOf(t, `{"type":"Table","firstRowAsHeader":false,"rows":[`+row("um", "dois")+`]}`)
	if got := cellsOf(t, bs[0]); got[0] != "um | dois" {
		t.Errorf("with no heading it is %q", got)
	}
	_, bs = cardOf(t, `{"type":"Table","rows":[`+row("só")+`,`+row("uma")+`]}`)
	if len(bs) != 1 || bs[0]["type"] != "section" {
		t.Errorf("a single column is %v", bs)
	}
}

// Columns with as many texts in each are a table too, and two are names and values; any
// other set is read one column after the other.
func TestCardColumns(t *testing.T) {
	col := func(texts ...string) string {
		for i, s := range texts {
			w := ""
			if b, ok := strings.CutPrefix(s, "*"); ok {
				s, w = b, `,"weight":"Bolder"`
			}
			texts[i] = `{"type":"TextBlock","text":"` + s + `"` + w + `}`
		}
		return `{"type":"Column","items":[` + strings.Join(texts, ",") + `]}`
	}
	set := func(cs ...string) string { return `{"type":"ColumnSet","columns":[` + strings.Join(cs, ",") + `]}` }

	a, bs := cardOf(t, set(col("*Ambiente:", "*Região:"), col("produção", "sul")))
	if len(bs) != 1 || len(bs[0]["fields"].([]any)) != 2 || len(a.Fields) != 2 || a.Fields[1].Title != "Região" || a.Fields[1].Value != "sul" {
		t.Errorf("names and values are %v, %v", bs, a.Fields)
	}
	_, bs = cardOf(t, set(col("*Rota", "busca", "carrinho"), col("*Tempo", "340 ms", "120 ms")))
	if got := cellsOf(t, bs[0]); got[0] != "*Rota* | *Tempo*" || got[2] != "carrinho | 120 ms" {
		t.Errorf("two columns with a heading are %q", got)
	}
	_, bs = cardOf(t, set(col("a", "b"), col("c", "d"), col("e", "f")))
	if got := cellsOf(t, bs[0]); got[0] != "a | c | e" || got[1] != "b | d | f" {
		t.Errorf("three columns are %q", got)
	}
	a, bs = cardOf(t, set(col("Painel", "Time"), col("[abrir](https://x.example/p?a=1&b=2)", "P&D **já**")))
	if len(a.Fields) != 2 || a.Fields[0].Value != "<https://x.example/p?a=1&amp;b=2|abrir>" || a.Fields[1].Value != "P&amp;D *já*" {
		t.Errorf("marks in names and values are %+v", a.Fields)
	}
	_, bs = cardOf(t, `{"type":"ColumnSet","selectAction":{"type":"Action.OpenUrl","title":"Abrir","url":"https://x.example/abc"},"columns":[`+col("a", "b")+`,`+col("c", "d")+`]}`)
	if raw, _ := json.Marshal(bs); !strings.Contains(string(raw), "https://x.example/abc") || !strings.Contains(string(raw), `"fields"`) {
		t.Errorf("what the columns open isn't in %s", raw)
	}
	_, bs = cardOf(t, `{"type":"Table","rows":[{"type":"TableRow","cells":[{"type":"TableCell","items":[`+set(col("Erros", "Avisos"), col("12", "3"))+`]},{"type":"TableCell","items":[{"type":"TextBlock","text":"busca"}]}]}]}`)
	if got := cellsOf(t, bs[0]); !strings.Contains(got[0], "Erros 12") || !strings.Contains(got[0], "Avisos 3") || !strings.Contains(got[0], "busca") {
		t.Errorf("columns in a cell are %q", got)
	}
	for name, s := range map[string]string{
		"one line":  set(col("x"), col("y")),
		"uneven":    set(col("x", "y"), col("z")),
		"a picture": `{"type":"ColumnSet","columns":[` + col("x", "y") + `,{"type":"Column","items":[{"type":"TextBlock","text":"w"},{"type":"Image","url":"https://x.example/a.png"}]}]}`,
	} {
		if _, bs = cardOf(t, s); bs[0]["type"] != "section" || bs[0]["fields"] != nil {
			t.Errorf("%s: %v", name, bs)
		}
	}
}

// An address in a cell whose parameters are names of characters in HTML.
func TestCardCellLink(t *testing.T) {
	const u = "https://x.example/console?id=1&region=sa-east-1&timestamp=5&section=2"
	_, bs := cardOf(t, `{"type":"Table","rows":[{"type":"TableRow","cells":[{"type":"TableCell","items":[{"type":"TextBlock","text":"a"}]},
		{"type":"TableCell","items":[{"type":"ActionSet","actions":[{"type":"Action.OpenUrl","title":"Abrir","url":"`+u+`"}]}]}]}]}`)
	var at []string
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case []any:
			for _, x := range v {
				walk(x)
			}
		case map[string]any:
			if s, ok := v["url"].(string); ok {
				at = append(at, s)
			}
			for _, x := range v {
				walk(x)
			}
		}
	}
	for _, b := range bs {
		walk(map[string]any(b))
	}
	if len(at) != 1 || at[0] != u {
		t.Errorf("it opens %q", at)
	}
}
