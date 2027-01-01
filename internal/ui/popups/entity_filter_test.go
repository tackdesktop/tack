package popups

import (
	"slices"
	"strings"
	"testing"

	"gioui.org/layout"

	"github.com/some-du6e/clack/internal/fakeslack"
)

// From and In of a search list who and where the results are from, find anybody and any
// place by name, and take more than one.
func TestEntityFilter(t *testing.T) {
	e := srNewEnv(t, false)
	v, d := srView(t, e, fakeslack.SearchWord, false)
	c := e.h.Core()
	open := func(key string, slot int) *srFacetSelect {
		t.Helper()
		sugg := v.fromSugg
		if key == "in" {
			sugg = v.inSugg
		}
		v.entityMenu(srTestGtx(), key, slot, sugg)
		s, ok := lastShown[*srFacetSelect](e.h)
		if !ok {
			t.Fatalf("%s opened no list", key)
		}
		d.over = func(gtx layout.Context) { s.Layout(gtx) }
		d.frame()
		return s
	}
	rows := func(s *srFacetSelect) (chosen, others []string, clear bool) {
		for _, r := range s.rows {
			switch {
			case r.kind == srFRClear:
				clear = true
			case r.kind == srFROption && slices.Contains(s.chosen(), r.value):
				chosen = append(chosen, r.value)
			case r.kind == srFROption:
				others = append(others, r.value)
			}
		}
		return chosen, others, clear
	}
	pick := func(s *srFacetSelect, id string) {
		t.Helper()
		i := slices.IndexFunc(s.rows, func(r srFacetRow) bool { return r.kind == srFROption && r.value == id })
		if i < 0 {
			t.Fatalf("%s isn't there: %v", id, s.rows)
		}
		s.pick(i)
		d.frame()
	}
	find := func(s *srFacetSelect, q string) {
		t.Helper()
		s.ed.SetText(q)
		d.frame()
		d.until(t, "what is found for "+q, func() bool { return s.query == q && s.due.IsZero() })
		d.frame()
	}

	s := open("from", srPFrom)
	self := c.Self().ID
	_, sugg, _ := rows(s)
	if len(sugg) == 0 || len(sugg) > 5 || !slices.Contains(sugg, self) {
		t.Fatalf("suggests %v", sugg)
	}
	if x := d.scan(); !srHas(x, "Suggestions") || !srHas(x, c.Self().Name+" (you)") {
		t.Errorf("it draws %q", x)
	}
	var other string // somebody who isn't suggested
	for _, u := range c.KnownUsers() {
		if !u.IsBot && !u.AppUser && !u.Deleted && !slices.Contains(sugg, u.ID) && u.ID != "USLACKBOT" {
			other = u.ID
			find(s, strings.ToLower(u.Name))
			if _, hits, _ := rows(s); !slices.Contains(hits, other) {
				t.Errorf("%q finds %v", u.Name, hits)
			}
			break
		}
	}
	if other == "" {
		t.Fatal("everybody is suggested")
	}
	pick(s, other)
	if x := rowsValues(s); slices.Contains(x, s.query) {
		t.Errorf("what is typed is offered as somebody: %v", x)
	}
	find(s, "zzqqxx")
	if x := d.scan(); !srHas(x, "Nothing found") {
		t.Errorf("for nobody it draws %q", x)
	}
	find(s, "")
	pick(s, self)
	chosen, sugg, clear := rows(s)
	if !slices.Equal(chosen, []string{other, self}) || !clear || slices.Contains(sugg, self) {
		t.Errorf("two picked: %v, %v, clear all %v", chosen, sugg, clear)
	}
	if got := v.values("from"); !slices.Equal(got, []string{"<@" + other + ">", "<@" + self + ">"}) {
		t.Errorf("the query has %v", got)
	}
	pick(s, other)
	if got := v.values("from"); !slices.Equal(got, []string{"<@" + self + ">"}) {
		t.Errorf("one taken off, the query has %v", got)
	}
	o, _ := c.User(other)
	find(s, o.Name)
	pick(s, other)
	find(s, "")
	s.pick(slices.IndexFunc(s.rows, func(r srFacetRow) bool { return r.kind == srFRClear }))
	if got := v.values("from"); len(got) != 0 {
		t.Errorf("cleared, the query has %v", got)
	}
	s.Dismiss()

	// what was typed by hand is one of them too
	u, _ := c.User(other)
	v.setQuery(v.q.Toggle("from", "me").Toggle("from", "@"+u.Handle))
	s = open("from", srPFrom)
	if chosen, _, _ := rows(s); !slices.Equal(chosen, []string{self, other}) {
		t.Errorf("from:me from:@%s picks %v", u.Handle, chosen)
	}
	pick(s, self)
	if got := v.values("from"); !slices.Equal(got, []string{"@" + u.Handle}) {
		t.Errorf("me taken off, the query has %v", got)
	}
	s.Dismiss()

	s = open("in", srPIn)
	var ch string
	for _, cv := range c.RecentSnapshot().Convs {
		if cv.Kind == "channel" {
			ch = cv.ID
			find(s, cv.Name)
			break
		}
	}
	pick(s, ch)
	if got := v.values("in"); !slices.Equal(got, []string{"<#" + ch + ">"}) {
		t.Errorf("the query has %v", got)
	}
	cv, _ := c.Conv(ch)
	if got := v.refName("in", "<#"+ch+">"); got != "#"+cv.Name {
		t.Errorf("the pill says %q", got)
	}
	d.over = nil
}

func rowsValues(s *srFacetSelect) (out []string) {
	for _, r := range s.rows {
		out = append(out, r.value)
	}
	return out
}

// What only Slack has isn't offered where another service answers.
func TestFiltersElsewhere(t *testing.T) {
	for _, slack := range []bool{true, false} {
		e := srNewEnv(t, false)
		v, _ := srView(t, e, fakeslack.SearchWord, false)
		e.h.Core().NotSlack = !slack
		var got []string
		for _, it := range v.fileTypeItems() {
			got = append(got, it.Key)
		}
		for _, k := range []string{"Lists", "Canvases & Posts", "Snippets", "Huddle AI Notes"} {
			if slices.Contains(got, LabelKey(k)) != slack {
				t.Errorf("Slack %v: %s among %v", slack, k, got)
			}
		}
		if !slices.Contains(got, LabelKey("PDFs")) {
			t.Errorf("no PDFs among %v", got)
		}
		v.visible = nil
		v.moreMenu(srTestGtx())
		var all []string
		var walk func([]MenuItem)
		walk = func(items []MenuItem) {
			for _, it := range items {
				all = append(all, it.Label)
				walk(it.Sub)
			}
		}
		walk(srMenu(e.h).items)
		for _, k := range []string{"Action", "In Activity"} {
			if slices.Contains(all, k) != slack {
				t.Errorf("Slack %v: %s among %v", slack, k, all)
			}
		}
	}
}
