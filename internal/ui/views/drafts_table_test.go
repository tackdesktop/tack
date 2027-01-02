package views

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"net/url"
	"strings"
	"testing"
	"time"

	"gioui.org/layout"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/composer"
)

// A draft and a scheduled message that have a table keep it as their words change here: in
// their blocks, or in an attachment on Slack.
func TestDraftsEditTable(t *testing.T) {
	const table = `{"type":"table","rows":[[{"type":"raw_text","text":"Rota"},{"type":"raw_text","text":"Tempo"}],[{"type":"raw_text","text":"busca"},{"type":"raw_text","text":"340"}]]}`
	const words = `[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"veja"}]}]}]`
	for i := range 8 {
		teams, only, later := i&1 != 0, i&2 != 0, i&4 != 0
		t.Run(fmt.Sprintf("in blocks %v, only a table %v, scheduled %v", teams, only, later), func(t *testing.T) {
			var saved url.Values
			app, _ := vkFake(t, func(method string, f url.Values) (any, bool) {
				if method == "drafts.update" {
					saved = f
				}
				return nil, false
			})
			app.NotSlack = teams
			ctx := context.Background()
			o := core.DraftOpts{Channel: app.S.ConvIDs()[0], Blocks: json.RawMessage(words)}
			if only {
				o.Blocks = json.RawMessage(`[]`)
			}
			if teams {
				o.Blocks = slack.WithTable(o.Blocks, json.RawMessage(table))
			} else {
				o.Attachments = json.RawMessage(`[{"blocks":[` + table + `]}]`)
			}
			if later {
				o.DateScheduled = time.Now().Add(time.Hour).Unix()
			}
			dr, err := app.SaveDraft(ctx, o)
			if err != nil {
				t.Fatal(err)
			}
			d := NewDrafts(newKBHost(app, false))
			e := &vaEnv{size: image.Pt(1000, 900)}
			e.draw = func(gtx layout.Context) { d.Layout(gtx) }
			e.until(t, "drafts", func() bool { return d.findDraft(dr.ID) != nil })
			save := func(what string, change func()) url.Values {
				t.Helper()
				d.startEdit(d.findDraft(dr.ID))
				e.frame()
				change()
				saved = nil
				d.saveEdit()
				e.until(t, what, func() bool { return d.edit == nil })
				if saved == nil || saved.Get("draft_id") != dr.ID || (saved.Get("date_scheduled") > "0") != later {
					t.Fatalf("%s: saved %v", what, saved)
				}
				if slack.TableOf([]byte(saved.Get("blocks"))) == nil && !strings.Contains(saved.Get("attachments"), "busca") {
					t.Errorf("%s: its table went: %v", what, saved)
				}
				return saved
			}
			f := save("words put in", func() {
				if s := d.edit.ed.Doc().Text(); only && s != "" || !only && s != "veja" {
					t.Errorf("the field began with %q", s)
				}
				d.edit.ed.InsertText("mudei ")
			})
			if !strings.Contains(f.Get("blocks"), "mudei") {
				t.Errorf("the words aren't in it: %v", f)
			}
			f = save("words taken out", func() { d.edit.ed.SetDoc(composer.NewDoc()) })
			if strings.Contains(f.Get("blocks"), "mudei") {
				t.Errorf("the words stayed: %v", f)
			}
		})
	}
}
