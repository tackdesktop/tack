package popups

import (
	"image"
	"net/url"
	"strings"
	"testing"

	"github.com/some-du6e/clack/internal/fakeslack"
)

// A search that answers in two parts: what is at hand shows at once, the
// rest takes its place, and a rest that fails takes nothing away. With
// nothing at hand the page is still loading, not empty.
func TestSearchPartial(t *testing.T) {
	e := srNewEnv(t, false)
	rest := make(chan struct{})
	t.Cleanup(func() { e.fs.SetHook(nil) })
	e.fs.SetHook(func(method string, f url.Values) (any, bool) {
		q := f.Get("query")
		if method != "search.modules.messages" || !strings.HasPrefix(q, "zqpartial") {
			return nil, false
		}
		all := f.Get("tack_rest") != ""
		if all {
			<-rest
			if q == "zqpartialfails" {
				return map[string]any{"ok": false, "error": "internal_error"}, true
			}
		}
		stamps := []string{"1762516100.000100"}
		if q == "zqpartialempty" {
			stamps = nil
		}
		if all {
			stamps = append(stamps, "1762516000.000100")
		}
		items := []any{}
		for _, ts := range stamps {
			items = append(items, map[string]any{"iid": "I" + ts, "team": fakeslack.TeamID,
				"channel":  map[string]any{"id": "C0FAKE00002", "name": "synthetic", "is_channel": true, "teams": []string{fakeslack.TeamID}},
				"messages": []any{map[string]any{"ts": ts, "user": e.fs.UserIDs()[1], "iid": "I" + ts, "text": q}}})
		}
		return map[string]any{"ok": true, "query": q, "module": "messages", "filters": map[string]any{}, "items": items, "tack_partial": !all,
			"pagination":         map[string]any{"total_count": len(items), "page": 1, "per_page": 20, "page_count": 1, "first": 1, "last": len(items)},
			"filter_suggestions": map[string]any{"in": []any{}, "from": []any{}}}, true
	})
	open := func(q string) (*SearchView, *srDrv) {
		v := NewSearchView(e.h, q)
		v.SetOrigin(image.Pt(0, 0))
		return v, &srDrv{size: image.Pt(1280, 800), w: v}
	}
	v, d := open("zqpartialsome")
	d.until(t, "what is at hand", func() bool { return v.started && !v.loading && len(v.cards) == 1 })
	none, dn := open("zqpartialempty")
	for range 20 {
		dn.frame()
	}
	if !none.loading || len(none.cards) != 0 {
		t.Error("nothing at hand was shown as nothing found")
	}
	bad, db := open("zqpartialfails")
	db.until(t, "what is at hand", func() bool { return bad.started && !bad.loading && len(bad.cards) == 1 })
	close(rest)
	d.until(t, "the rest", func() bool { return len(v.cards) == 2 && len(v.msgs) == 2 && v.total == 2 })
	dn.until(t, "the rest of nothing", func() bool { return !none.loading && len(none.cards) == 1 })
	for range 40 {
		db.frame()
	}
	if bad.err != "" || len(bad.cards) != 1 {
		t.Errorf("the failure took the results away: %q, %d cards", bad.err, len(bad.cards))
	}
}
