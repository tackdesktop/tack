package views

import (
	"context"
	"encoding/json"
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

// The words of a scheduled message are changed, and what it answers isn't among them: it stays
// as it is, once.
func TestDraftsEditAnswer(t *testing.T) {
	var saved url.Values
	app, _ := vkFake(t, func(method string, f url.Values) (any, bool) {
		if method == "drafts.update" {
			saved = f
		}
		return nil, false
	})
	app.NotSlack = true
	quote := slack.QuoteBlock("1700000000.000100", "Ana", "quando sobe?")
	dr, err := app.SaveDraft(context.Background(), core.DraftOpts{Channel: app.S.ConvIDs()[0], DateScheduled: time.Now().Add(time.Hour).Unix(),
		Blocks: slack.WithQuote(quote, json.RawMessage(`[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"amanhã"}]}]}]`))})
	if err != nil {
		t.Fatal(err)
	}
	d := NewDrafts(newKBHost(app, false))
	e := &vaEnv{size: image.Pt(1000, 900)}
	e.draw = func(gtx layout.Context) { d.Layout(gtx) }
	e.until(t, "the page", func() bool { return d.findDraft(dr.ID) != nil })
	d.startEdit(d.findDraft(dr.ID))
	e.frame()
	if got := d.edit.ed.Doc().Mrkdwn(); got != "amanhã" {
		t.Errorf("what is changed is %q", got)
	}
	doc := composer.NewDoc()
	doc.Insert(0, "amanhã cedo", composer.Attr{})
	d.edit.ed.SetDoc(doc)
	d.saveEdit()
	e.until(t, "the save", func() bool { return d.edit == nil })
	of, rest := slack.CutQuote(json.RawMessage(saved.Get("blocks")))
	if of != "1700000000.000100" || strings.Contains(string(rest), "quando sobe?") || slack.Said("", rest) != "amanhã cedo" {
		t.Errorf("it is saved as %s", saved.Get("blocks"))
	}
}
