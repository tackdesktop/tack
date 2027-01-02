package composer

import (
	"encoding/json"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/slack"
)

// What is a table and what is text, as Slack's composer tells.
func TestSheetOf(t *testing.T) {
	row := func(n int) string { return strings.Repeat("a\t", n-1) + "a" }
	page := func(rows string) string { return "<html><body><table>" + rows + "</table></body></html>" }
	for _, c := range []struct {
		name, text, page string
		want             [][]string
		big              bool
	}{
		{name: "two by two", text: "a\tb\nc\td\n", want: [][]string{{"a", "b"}, {"c", "d"}}},
		{name: "blank rows after it", text: "a\tb\nc\td\n\t\n\n", want: [][]string{{"a", "b"}, {"c", "d"}}},
		{name: "an empty cell", text: "a\tb\n\td", want: [][]string{{"a", "b"}, {"", "d"}}},
		{name: "quotes", text: "a\t\"b \"\"c\"\"\nd\te\"\nf\tg", want: [][]string{{"a", "b \"c\"\nd\te"}, {"f", "g"}}},
		{name: "more after a quote", text: "a\tb\n\"A\" big\t10\n\"B\"\t\"\"", want: [][]string{{"a", "b"}, {"\"A\" big", "10"}, {"B", ""}}},
		{name: "a quote that doesn't close", text: "a\tb\n\"5 in\t2", want: [][]string{{"a", "b"}, {"\"5 in", "2"}}},
		{name: "one row", text: "a\tb"},
		{name: "one column", text: "a\nb"},
		{name: "rows of other widths", text: "a\tb\nc\td\te"},
		{name: "a blank row inside", text: "a\tb\n\nc\td"},
		{name: "a list", text: "•\tone\n•\ttwo"},
		{name: "a numbered list", text: "1.\tone\n(b)\ttwo\niv)\tthree"},
		{name: "a numbered list that is a table", text: "1.\tone\n2.\ttwo", page: page("<tr><td>1.</td><td>one</td></tr>"), want: [][]string{{"1.", "one"}, {"2.", "two"}}},
		{name: "an outline", text: "\tone\n\ttwo", page: page("<tr><td>x</td><td>one</td></tr>")},
		{name: "a column of numbers", text: "1\tone\n2\ttwo", want: [][]string{{"1", "one"}, {"2", "two"}}},
		{name: "the most columns", text: row(20) + "\n" + row(20), want: [][]string{strings.Split(row(20), "\t"), strings.Split(row(20), "\t")}},
		{name: "too wide", text: row(21) + "\n" + row(21), want: [][]string{strings.Split(row(21), "\t"), strings.Split(row(21), "\t")}, big: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, big := sheetOf(c.text, c.page)
			if !reflect.DeepEqual(got, c.want) || big != c.big {
				t.Errorf("%q, %v; want %q, %v", got, big, c.want, c.big)
			}
		})
	}
	if rows, big := sheetOf(strings.Repeat("a\tb\n", 101), ""); len(rows) != 101 || !big {
		t.Errorf("101 rows: %d, %v", len(rows), big)
	}
	if _, big := sheetOf(strings.Repeat("x", 9997)+"\ta\nb\tc", ""); big {
		t.Error("10,000 characters are too many")
	}
	if _, big := sheetOf(strings.Repeat("x", 9998)+"\ta\nb\tc", ""); !big {
		t.Error("10,001 characters are not")
	}
}

// Its first row is bold, a sheet's mark for text goes, and nobody is called.
func TestTableBlock(t *testing.T) {
	raw := tableBlock([][]string{{"Nome", ""}, {"'=1+1", "https://contoso.example/a"}, {"@canal", "'quoted'"}})
	var b struct {
		Rows [][]struct {
			Type, Text string
			Elements   []struct{ Elements []map[string]any }
		}
	}
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatal(err)
	}
	head := b.Rows[0][0].Elements[0].Elements[0]
	if head["text"] != "Nome" || !reflect.DeepEqual(head["style"], map[string]any{"bold": true}) || b.Rows[0][1].Type != "raw_text" {
		t.Errorf("the first row is %+v", b.Rows[0])
	}
	if b.Rows[1][0].Text != "=1+1" || b.Rows[2][0].Text != "@canal" || b.Rows[2][1].Text != "'quoted'" {
		t.Errorf("the others are %+v", b.Rows[1:])
	}
	if l := b.Rows[1][1].Elements[0].Elements[0]; l["type"] != "link" || l["url"] != "https://contoso.example/a" {
		t.Errorf("the address is %v", l)
	}
	if d := newDraftTable(raw); d.head != "Nome, " || d.next != "=1+1, https://contoso.example/a" {
		t.Errorf("it says %q and %q", d.head, d.next)
	}
}

// linkToaster is a window whose toasts have a link.
type linkToaster struct {
	*ovHost
	said string
	do   func()
}

func (h *linkToaster) ToastRetry(parts []i18n.Part, icon string, retry func()) {
	h.said, h.do = i18n.Plain(parts), retry
}

const twoByTwo = "Rota\tTempo\nbusca\t340"

func TestPasteTable(t *testing.T) {
	for _, c := range []struct {
		name     string
		notSlack bool
	}{{"Slack", false}, {"elsewhere", true}} {
		t.Run(c.name, func(t *testing.T) {
			p, a, b := two(t)
			a.api.a.NotSlack = c.notSlack
			h := &linkToaster{ovHost: &ovHost{slickHost: p.e.h}}
			a.h = h
			table := func(c *Composer) bool { return c.att.draftTable() != nil }

			a.ed.InsertText("veja")
			a.ed.paste(twoByTwo)
			p.turns(3)
			if !table(a) || !table(b) || wrote(a) != "veja" || !strings.HasPrefix(h.said, "Table added as an attachment.") {
				t.Fatalf("pasted: %v, %v, %q, and it says %q", table(a), table(b), wrote(a), h.said)
			}
			p.turns(200)
			saved := append(p.e.slack.called("drafts.create"), p.e.slack.called("drafts.update")...)
			last := saved[len(saved)-1]
			if in, at := slack.TableOf([]byte(last.Get("blocks"))) != nil, strings.Contains(last.Get("attachments"), `"table"`); in != c.notSlack || at == c.notSlack {
				t.Errorf("saved in its blocks %v, in its attachments %v", in, at)
			}
			if d := tableFromDraft([]byte(last.Get("blocks")), []byte(last.Get("attachments"))); d == nil || d.head != "Rota, Tempo" {
				t.Errorf("read back from the draft: %+v", d)
			}

			had := a.att.draftTable()
			a.ed.paste("c\td\ne\tf") // a second one
			if a.att.draftTable() != had || wrote(a) != "veja" || !strings.HasPrefix(h.said, "Only 1 table") {
				t.Errorf("another: %q, and it says %q", wrote(a), h.said)
			}
			h.do() // as text
			p.turns(3)
			if wrote(a) != "vejac\td\ne\tf" || !table(a) {
				t.Errorf("as text: %q", wrote(a))
			}
			a.ed.Undo()

			a.submit()
			p.turns(100)
			sent := p.e.slack.called("chat.postMessage")
			if len(sent) != 1 || table(a) || wrote(a) != "" {
				t.Fatalf("%d sent, and %v is left", len(sent), table(a))
			}
			blocks, atts := sent[0].Get("blocks"), sent[0].Get("attachments")
			if in, at := slack.TableOf([]byte(blocks)) != nil, strings.Contains(atts, `"table"`); in != c.notSlack || at == c.notSlack || !strings.Contains(blocks, "veja") {
				t.Errorf("sent %s with %s", blocks, atts)
			}

			a.ed.paste(twoByTwo)
			p.turns(3)
			h.do() // Undo
			p.turns(3)
			if table(a) || wrote(a) != twoByTwo {
				t.Errorf("undone: %v, %q", table(a), wrote(a))
			}
			a.ed.SetDoc(NewDoc())
			a.ed.paste(twoByTwo) // alone
			a.submit()
			p.turns(100)
			if sent = p.e.slack.called("chat.postMessage"); len(sent) != 2 {
				t.Errorf("a table by itself: %d sent", len(sent))
			}

			p.refuses(true)
			a.ed.InsertText("de novo")
			a.ed.paste(twoByTwo)
			a.submit()
			p.e.until(15*time.Second, "it back", p.frame, func() bool { return !a.ed.Empty() })
			p.refuses(false)
			if !table(a) || wrote(a) != "de novo" {
				t.Errorf("refused: %v, %q", table(a), wrote(a))
			}

			a.schedule(time.Now().Add(time.Hour))
			if table(a) || !a.ed.Empty() {
				t.Error("scheduled, it is still there")
			}
			var later url.Values
			p.e.until(15*time.Second, "it scheduled", p.frame, func() bool {
				for _, v := range p.e.slack.called("drafts.update") {
					if v.Get("date_scheduled") != "" {
						later = v
					}
				}
				return later != nil
			})
			if d := tableFromDraft([]byte(later.Get("blocks")), []byte(later.Get("attachments"))); d == nil || !strings.Contains(later.Get("blocks"), "de novo") {
				t.Errorf("scheduled without its table: %v", later)
			}
		})
	}
}

// One that is too big goes in as text, and can be a snippet.
func TestPasteBigTable(t *testing.T) {
	p, a, _ := two(t)
	h := &linkToaster{ovHost: &ovHost{slickHost: p.e.h}}
	a.h = h
	a.ed.InsertText("antes ")
	big := strings.TrimRight(strings.Repeat("a\tb\n", 101), "\n")
	a.ed.paste(big)
	if a.att.draftTable() != nil || wrote(a) != "antes "+big || !strings.HasPrefix(h.said, "This table is too big") {
		t.Fatalf("%q, and it says %q", wrote(a)[:20], h.said)
	}
	a.ed.InsertText(" e depois")
	h.do()
	p.turns(3)
	d := lastSnippet
	if d == nil || d.spec.text != big || d.typ != "tsv" || wrote(a) != "antes  e depois" {
		t.Fatalf("the snippet has %+v, and the field %q", d, wrote(a))
	}
	a.ed.InsertText(", e mais") // it was sent, failed, and is open again
	d.cancel()
	if p.turns(3); wrote(a) != "antes  e depois, e mais" {
		t.Errorf("given up, the field has %q", wrote(a))
	}
}

// A table goes with the files, where it is one of the message's own blocks, with words or not.
func TestTableWithFiles(t *testing.T) {
	for _, words := range []string{"", "veja"} {
		p, a, _ := two(t)
		a.api.a.NotSlack = true
		if words != "" {
			a.ed.InsertText(words)
		}
		if !a.att.add("f.txt", []byte("x")) {
			t.Fatal("no file")
		}
		a.ed.paste(twoByTwo)
		p.turns(50)
		if a.att.draftTable() == nil || a.att.Len() != 1 {
			t.Fatalf("the field has %d files, a table %v", a.att.Len(), a.att.draftTable() != nil)
		}
		a.submit()
		p.turns(200)
		sent := p.e.slack.called("files.share")
		if len(sent) != 1 {
			t.Fatalf("with %q: %d shares", words, len(sent))
		}
		b, n := sent[0].Get("blocks"), 1
		if words != "" {
			n = 2
		}
		var bs []json.RawMessage
		_ = json.Unmarshal([]byte(b), &bs)
		if slack.TableOf([]byte(b)) == nil || len(bs) != n || !strings.Contains(b, words) {
			t.Errorf("with %q went %s", words, b)
		}

		// and what it answers
		a.Quote(core.Message{TS: "1700000000.000100", Username: "Ana", Text: "what"})
		if !a.att.add("g.txt", []byte("y")) {
			t.Fatal("no file")
		}
		p.turns(50)
		a.submit()
		p.turns(200)
		if sent = p.e.slack.called("files.share"); len(sent) != 2 {
			t.Fatalf("%d shares", len(sent))
		}
		if ts, rest := slack.CutQuote([]byte(sent[1].Get("blocks"))); ts != "1700000000.000100" || len(rest) != 0 {
			t.Errorf("the answer went %s", sent[1].Get("blocks"))
		}
	}
}

// So does a GIF, where the files and the message go together; on Slack it waits for them.
func TestGIFWithFiles(t *testing.T) {
	for _, notSlack := range []bool{true, false} {
		p, a, _ := two(t)
		a.api.a.NotSlack = notSlack
		a.ed.InsertText("veja")
		if !a.att.add("f.txt", []byte("x")) {
			t.Fatal("no file")
		}
		a.att.addGif(testGif("a").Selected(true))
		p.turns(50)
		a.submit()
		p.turns(200)
		sent := p.e.slack.called("files.share")
		if len(sent) != 1 {
			t.Fatalf("%d shares", len(sent))
		}
		b := sent[0].Get("blocks")
		if went := strings.Contains(b, `"is_animated":true`); went != notSlack || (a.att.gifCount() == 0) != notSlack || !strings.Contains(b, "veja") {
			t.Errorf("not on Slack %v: went %s, and %d GIFs are left", notSlack, b, a.att.gifCount())
		}
	}
}

// The GIF of a draft is that draft's: another that takes its place in the field comes without it.
func TestStashedGIF(t *testing.T) {
	p, a, _ := two(t)
	a.att.addGif(testGif("a").Selected(true))
	p.turns(50)
	SelectStashedDraft(p.e.h, a, tChGen, "", core.Draft{ID: "Dr9", Text: "the picked one"})
	p.e.until(15*time.Second, "the other draft", p.frame, func() bool { return wrote(a) == "the picked one" })
	if n := a.att.gifCount(); n != 0 {
		t.Errorf("it has %d GIFs of the one before", n)
	}
	gif := gifAttachments([]*draftGif{{sel: testGif("b").Selected(true)}}, true)
	SelectStashedDraft(p.e.h, a, tChGen, "", core.Draft{ID: "Dr10", Text: "with one", Attachments: gif})
	p.e.until(15*time.Second, "the draft with a GIF", p.frame, func() bool { return wrote(a) == "with one" })
	if n := a.att.gifCount(); n != 1 {
		t.Errorf("it has %d GIFs, and its own is one", n)
	}
}

// In code, as plain text and in an edit it is text.
func TestPasteTableAsText(t *testing.T) {
	_, a, _ := two(t)
	a.ed.plainPaste = true
	a.ed.paste(twoByTwo)
	if a.att.draftTable() != nil || wrote(a) != twoByTwo {
		t.Errorf("as plain text: %q", wrote(a))
	}
	a.ed.SetDoc(NewDoc())
	a.ed.SetBlock(CodeBlock)
	a.ed.paste(twoByTwo)
	if a.att.draftTable() != nil || !strings.Contains(wrote(a), twoByTwo) {
		t.Errorf("in code: %q", wrote(a))
	}
}
