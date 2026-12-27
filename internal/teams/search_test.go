package teams

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func searchSetup(t *testing.T) (*Bridge, *fakePage, func(q string, rest bool) (string, bool)) {
	b, p, call := serveRemote(t)
	ch, _ := b.idOf(chatID)
	day := func(d time.Duration) string { return fmt.Sprint(time.Now().Add(-d).UnixMilli()) }
	msg := func(id, text string) string {
		return `{"id":"` + id + `","messagetype":"RichText/Html","content":"` + text + `","from":"8:orgid:ana"}`
	}
	p.set("conversations/"+chatID+"/messages", `{"messages":[`+strings.Join([]string{
		msg(day(min(time.Minute, time.Since(dayStart(time.Now())))), "<p>Reunião às 10h</p>"),
		msg(day(50*24*time.Hour), "<p>a reuniao antiga</p>"),
		msg(day(51*24*time.Hour), "<p>veja <a href='https://contoso.example/x'>aqui</a> às dez</p>")}, ",")+`]}`)
	if r := call("conversations.history", "channel", ch, "limit", "50"); r["ok"] != true {
		t.Fatal(r)
	}
	return b, p, func(q string, rest bool) (string, bool) {
		args := []string{"query", q, "page", "1", "count", "20", "highlight", "1"}
		if rest {
			args = append(args, "tack_rest", "1")
		}
		r := call("search.modules.messages", args...)
		var out []string
		items, _ := r["items"].([]any)
		for _, it := range items {
			m := it.(map[string]any)["messages"].([]any)[0].(map[string]any)
			out = append(out, m["text"].(string))
		}
		partial, _ := r["tack_partial"].(bool)
		return strings.Join(out, "¦"), partial
	}
}

// What is here shows without waiting for Teams, and the rest follows.
func TestSearchDoesNotWait(t *testing.T) {
	b, _, search := searchSetup(t)
	gate := make(chan struct{})
	b.remote.gate = gate // Teams doesn't answer
	begun := time.Now()
	got, partial := search("reuniao", false)
	if !partial || strings.Count(got, "¦") != 1 {
		t.Fatalf("partial %v: %q", partial, got)
	}
	if d := time.Since(begun); d > time.Second {
		t.Errorf("waited %v", d)
	}
	close(gate)
	if got, partial = search("reuniao", true); partial || strings.Count(got, "¦") != 1 {
		t.Errorf("the rest: partial %v: %q", partial, got)
	}
}

func TestSearchWords(t *testing.T) {
	_, _, search := searchSetup(t)
	for _, c := range []struct {
		q string
		n int
	}{
		{"reunião", 2}, {"REUNIAO", 2}, {"as 10h", 1}, {`"às dez"`, 1}, {`"dez às"`, 0}, {"reuniao -antiga", 1},
		{"reuniao after:yesterday", 1}, {"reuniao before:yesterday", 1}, {"reuniao on:hoje", 1}, {"has:link", 1}, {"has:file", 0},
		{"reuniao during:nonsense", 2}, {"during:today", 1},
	} {
		got, _ := search(c.q, true)
		n := 0
		if got != "" {
			n = strings.Count(got, "¦") + 1
		}
		if n != c.n {
			t.Errorf("%s found %d, want %d: %q", c.q, n, c.n, got)
		}
	}
	// the match is marked with its accents on
	if got, _ := search("reuniao on:today", true); !strings.Contains(got, "Reunião") || strings.HasPrefix(got, "Reunião") {
		t.Errorf("highlight: %q", got)
	}
}

// A channel is found by its name as Teams writes it, with spaces, or by its
// team's; here names have dashes.
func TestFindChannelByName(t *testing.T) {
	b, _, call := serveRemote(t)
	b.applyTeams([]Team{{ID: teamID, Name: "Loja Central", Channels: []Channel{{ID: teamID, Name: "General"}, {ID: "19:al@thread.tacv2", Name: "Operação da Loja - Alertas", Hidden: true}}}})
	id, _ := b.idOf("19:al@thread.tacv2")
	for q, want := range map[string]bool{"operação da loja": true, "operacao alertas": true, "Loja - Alertas": true, "operacao-da-loja": true, "central alertas": true, "operação vendas": false} {
		items, _ := call("search.modules.channels", "query", q)["items"].([]any)
		found := false
		for _, it := range items {
			found = found || it.(map[string]any)["id"] == id
		}
		if found != want {
			t.Errorf("%q: found %v, want %v", q, found, want)
		}
	}
}
