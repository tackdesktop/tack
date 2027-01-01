package popups

import (
	"slices"
	"testing"

	"gioui.org/io/key"
	"gioui.org/layout"

	"github.com/some-du6e/clack/internal/fakeslack"
	"github.com/some-du6e/clack/internal/slack"
)

// Enter right after typing takes who was typed, not who the letters before that found.
func TestEntityFilterEnterAtOnce(t *testing.T) {
	e := srNewEnv(t, false)
	v, d := srView(t, e, fakeslack.SearchWord, false)
	e.h.a.S.PutUsers([]slack.User{{ID: "U9ANA", Name: "ana", RealName: "Ana Modelo"}, {ID: "U9AND", Name: "andre", RealName: "Andre Exemplo"}})
	v.entityMenu(srTestGtx(), "from", srPFrom, v.fromSugg)
	s, _ := lastShown[*srFacetSelect](e.h)
	d.over = func(gtx layout.Context) { s.Layout(gtx) }
	d.frame()
	s.ed.SetText("an")
	d.frame()
	d.until(t, "an", func() bool { return s.query == "an" && s.due.IsZero() && len(s.rows) > 1 })
	d.frame()
	s.ed.SetText("andre")
	d.frame()
	d.r.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	d.frame()
	if got := v.values("from"); !slices.Equal(got, []string{"<@U9AND>"}) {
		t.Errorf("it takes %q", got)
	}
	s.ed.SetText("ninguem com esse nome")
	d.r.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	d.frame()
	d.frame()
	if got := v.values("from"); !slices.Equal(got, []string{"<@U9AND>"}) {
		t.Errorf("nobody has that name, and it takes %q", got)
	}
	// the letters and Enter in the same frame
	v.setQuery(v.q.Toggle("from", "<@U9AND>"))
	s.ed.SetText("an")
	d.frame()
	d.until(t, "an again", func() bool { return s.query == "an" && s.due.IsZero() && len(s.rows) > 1 })
	d.frame()
	s.ed.SetCaret(2, 2)
	d.r.Queue(key.EditEvent{Range: key.Range{Start: 2, End: 2}, Text: "dre"}, key.Event{Name: key.NameReturn, State: key.Press})
	d.frame()
	if got := v.values("from"); !slices.Equal(got, []string{"<@U9AND>"}) {
		t.Errorf("typed and entered at once, it takes %q; the field has %q", got, s.ed.Text())
	}
	if got := v.refID("in", "#andre"); got != "#andre" {
		t.Errorf("a channel's name is somebody's: %q", got)
	}
	// who a typed name is doesn't wait for a second look once they are here
	if got := v.refID("from", "@caio.novo"); got != "@caio.novo" {
		t.Fatalf("nobody yet: %q", got)
	}
	e.h.a.S.PutUsers([]slack.User{{ID: "U9CAI", Name: "caio.novo", RealName: "Caio Novo"}})
	d.until(t, "who came later", func() bool { return v.refID("from", "@caio.novo") == "U9CAI" })
}
