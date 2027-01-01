package demo

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/slack"
)

// condWorld is a world with a channel, one the viewer isn't in, a conversation
// of two and a group, and what asked of the service.
func condWorld(t *testing.T) (w *World, asked *[]Ask) {
	t.Helper()
	asked = &[]Ask{}
	people := []slack.User{{ID: SelfID, Name: "alex", RealName: "Alex Exemplo"}, {ID: "UANA", Name: "ana", RealName: "Ana Modelo"},
		{ID: "UBIA", Name: "bia", RealName: "Bia Amostra"}, {ID: "UCAU", Name: "cau", RealName: "Cau\u00e3 Teste"}}
	at := time.Date(2026, 12, 20, 12, 0, 0, 0, time.Local)
	ts := func(h int) string { return fmt.Sprintf("%d.000000", at.Add(time.Duration(h)*time.Hour).Unix()) }
	pdf := slack.File{ID: "F1", Name: "proposta.pdf", Title: "Proposta", Filetype: "pdf", User: "UANA", Created: at.Unix(), URLPrivate: "https://x.example/1"}
	xls := slack.File{ID: "F2", Name: "metas.xlsx", Title: "Metas", Filetype: "xlsx", User: "UBIA", Created: at.Add(72 * time.Hour).Unix(), URLPrivate: "https://x.example/2"}
	ws := &Workspace{Now: at, Users: people, Self: people[0], Replies: map[string]map[string][]slack.Message{}, Convs: []slack.Conversation{
		{ID: "C1", Name: "geral", IsChannel: true, IsMember: true},
		{ID: "C2", Name: "outro", IsChannel: true},
		{ID: "D1", IsIM: true, User: "UANA"},
		{ID: "G1", Name: "mpdm-1", IsMPIM: true, Members: []string{SelfID, "UANA", "UBIA"}},
	}, History: map[string][]slack.Message{
		"C1": {
			{TS: ts(5), User: "UANA", Text: "deploy sozinho"},
			{TS: ts(4), User: "UBIA", Text: "deploy com thread", ReplyCount: 1, ReplyUsers: []string{SelfID}, ThreadTS: ts(4)},
			{TS: ts(3), User: "UBIA", Text: "deployment", Files: []slack.File{xls}},
		},
		"C2": {{TS: ts(2), User: "UBIA", Text: "deploy de outro canal"}},
		"D1": {{TS: ts(1), User: "UANA", Text: "deploy da Ana", Files: []slack.File{pdf}, Reactions: []slack.Reaction{{Name: "tada", Users: []string{SelfID}}}},
			{TS: ts(0), User: SelfID, Text: "deploy meu"}},
		"G1": {{TS: ts(-1), User: "UBIA", Text: "deploy do grupo"}},
	}}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sess, err := StartCustom(ln, Custom{TeamName: "Contoso", TeamDomain: "contoso", Build: func(string) (*Workspace, error) { return ws, nil },
		Search: func(a Ask) []Found { *asked = append(*asked, a); return []Found{} }}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sess.Close)
	s := sess.World
	s.saved["D1/"+ts(1)] = &savedItem{ch: "D1", ts: ts(1), todo: "saved"}
	s.saved["C1/"+ts(5)] = &savedItem{ch: "C1", ts: ts(5), todo: "to_do"}
	return s, asked
}

func texts(t *testing.T, v any) []string {
	t.Helper()
	b, _ := json.Marshal(v)
	var r struct {
		Items []struct {
			Title    string
			Messages []struct{ Text string }
		}
	}
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, i := range r.Items {
		if i.Title != "" {
			out = append(out, i.Title)
		}
		for _, m := range i.Messages {
			out = append(out, strings.TrimPrefix(m.Text, "deploy "))
		}
	}
	return out
}

func TestSearchConds(t *testing.T) {
	w, _ := condWorld(t)
	for _, c := range []struct {
		q    string
		want []string
	}{
		{"deploy with:<@" + SelfID + ">", []string{"com thread", "da Ana", "meu", "do grupo"}},
		{"deploy with:<@UANA>", []string{"da Ana", "meu", "do grupo"}},
		{"deploy with:<@UANA> with:<@UBIA>", []string{"do grupo"}},
		{"deploy -with:<@UANA>", []string{"sozinho", "com thread", "deployment", "de outro canal"}},
		{"deploy to:me", []string{"da Ana", "do grupo"}},
		{"deploy to:<@UANA>", []string{"meu", "do grupo"}},
		{"deploy dm:<@UANA>", []string{"da Ana", "meu"}},
		{"deploy in:<@UANA>", []string{"da Ana", "meu"}},
		{"deploy in:@ana in:#geral", []string{"sozinho", "com thread", "deployment", "da Ana", "meu"}},
		{"deploy from:<@UANA> from:<@UBIA> -in:<#C1|geral da turma>", []string{"de outro canal", "da Ana", "do grupo"}},
		{"deploy -from:<@UBIA>", []string{"sozinho", "da Ana", "meu"}},
		{`deploy from:"caua teste"`, []string{}},
		{`deploy from:"ana modelo"`, []string{"sozinho", "da Ana"}},
		{"deploy is:dm", []string{"da Ana", "meu", "do grupo"}},
		{"deploy -is:dm", []string{"sozinho", "com thread", "deployment", "de outro canal"}},
		{"deploy is:saved", []string{"da Ana"}},
		{"deploy is:todos", []string{"sozinho"}},
		{"deploy is:thread", []string{"com thread"}},
		{"deploy has:file", []string{"deployment", "da Ana"}},
		{"deploy -has:file", []string{"sozinho", "com thread", "de outro canal", "meu", "do grupo"}},
		{"deploy hasmy::tada:", []string{"da Ana"}},
		{"deploy type:pdfs", []string{"da Ana"}},
		{"deploy type:pdfs type:spreadsheets", []string{"deployment", "da Ana"}},
		{"is:saved", []string{"da Ana"}},
		{"deploy has:action is:what -has:what", []string{"sozinho", "com thread", "deployment", "de outro canal", "da Ana", "meu", "do grupo"}}, // not known here
	} {
		if got := texts(t, w.searchMessages(url.Values{"query": {c.q}, "tack_rest": {"1"}}, false)); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.q, got, c.want)
		}
	}
	for k, want := range map[string][]string{
		"search_exact_matches_only": {"sozinho", "com thread", "de outro canal", "da Ana", "meu", "do grupo"},
		"search_only_my_channels":   {"sozinho", "com thread", "deployment", "da Ana", "meu", "do grupo"},
	} {
		if got := texts(t, w.searchMessages(url.Values{"query": {"deploy"}, k: {"true"}, "tack_rest": {"1"}}, false)); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", k, got, want)
		}
	}
}

// What the service is asked: whole words in quotes, and the conversations of
// who with: names, which is a word it doesn't know.
func TestSearchCondsAsked(t *testing.T) {
	w, asked := condWorld(t)
	for _, c := range []struct {
		q, exact string
		want     Ask
	}{
		{"deploy with:<@UANA>", "", Ask{Text: "deploy", In: []string{"D1", "G1"}}},
		{"deploy with:<@UANA> with:<@UBIA>", "", Ask{Text: "deploy", In: []string{"G1"}}},
		{"deploy with:me", "", Ask{Text: "deploy"}},
		{"deploy with:<@UANA> in:<#C1>", "", Ask{Text: "deploy", In: []string{"C1"}}},
		{`novo "a b" deploy`, "true", Ask{Text: `"novo" "a b" "deploy"`}},
	} {
		*asked = nil
		w.searchMessages(url.Values{"query": {c.q}, "search_exact_matches_only": {c.exact}, "tack_rest": {"1"}}, false)
		if len(*asked) != 1 || (*asked)[0].Text != c.want.Text || !slices.Equal((*asked)[0].In, c.want.In) {
			t.Errorf("%s: asked %+v, want %+v", c.q, *asked, c.want)
		}
	}
	*asked = nil
	if w.searchMessages(url.Values{"query": {"is:saved"}, "tack_rest": {"1"}}, false); len(*asked) != 0 {
		t.Errorf("it asks the service for what only is here: %+v", *asked)
	}
}

func TestFileConds(t *testing.T) {
	w, _ := condWorld(t)
	for _, c := range []struct {
		q    string
		want []string
	}{
		{"type:documents", []string{"Metas", "Proposta"}},
		{"type:pdfs", []string{"Proposta"}},
		{"-type:pdfs", []string{"Metas"}},
		{"from:<@UANA>", []string{"Proposta"}},
		{"from:<@UANA> from:<@UBIA>", []string{"Metas", "Proposta"}},
		{"-from:<@UANA>", []string{"Metas"}},
		{"in:<#C1> in:<@UANA>", []string{"Metas", "Proposta"}},
		{"in:<@UANA>", []string{"Proposta"}},
		{"with:<@UANA>", []string{"Proposta"}},
		{"before:2026-12-22", []string{"Proposta"}},
		{"after:2026-12-22", []string{"Metas"}},
		{"PROPÓSTA", []string{"Proposta"}},
		{"creator:<@UANA> creator:<@UBIA>", []string{"Metas", "Proposta"}},
		{"creator:<@UANA>", []string{"Proposta"}},
		{"-creator:<@UANA>", []string{"Metas"}},
		{"-metas", []string{"Proposta"}},
	} {
		v, _ := w.searchFiles(url.Values{"query": {c.q}})
		if got := texts(t, v); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.q, got, c.want)
		}
	}
}

// A file that came in a message with no date of its own is from when it was posted.
func TestFileCondsUndated(t *testing.T) {
	w, _ := condWorld(t)
	w.mu.Lock()
	for _, ms := range w.hist {
		for i := range ms {
			for j := range ms[i].Files {
				ms[i].Files[j].Created = 0
			}
		}
	}
	w.mu.Unlock()
	both := []string{"Metas", "Proposta"}
	for q, want := range map[string][]string{"on:2026-12-20": both, "after:2026-12-19": both, "during:2026-12": both, "before:2020-01-01": {}, "after:2026-12-20": {}} {
		v, _ := w.searchFiles(url.Values{"query": {q}})
		if got := texts(t, v); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", q, got, want)
		}
	}
}

// A name with a # is a channel's, and one with an @ somebody's, when both have it.
func TestSearchInOfOneName(t *testing.T) {
	w, _ := condWorld(t)
	w.mu.Lock()
	for i := range w.convs {
		if w.convs[i].ID == "C1" {
			w.convs[i].Name = "ana"
		}
	}
	w.mu.Unlock()
	channel, two := []string{"sozinho", "com thread", "deployment"}, []string{"da Ana", "meu"}
	for q, want := range map[string][]string{"in:#ana": channel, "in:ana": channel, "in:@ana": two, "in:<@UANA>": two, "in:<#C1|ana>": channel} {
		if got := texts(t, w.searchMessages(url.Values{"query": {"deploy " + q}, "tack_rest": {"1"}}, false)); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", q, got, want)
		}
	}
}
