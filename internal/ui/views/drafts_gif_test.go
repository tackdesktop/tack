package views

import (
	"context"
	"encoding/json"
	"image"
	"strings"
	"testing"

	"gioui.org/layout"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/ui/aloud"
)

// A draft that is only a GIF says which one.
func TestDraftsOnlyAGif(t *testing.T) {
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	app, _ := vkFake(t, nil)
	dr, err := app.SaveDraft(context.Background(), core.DraftOpts{Channel: app.S.ConvIDs()[0],
		Attachments: json.RawMessage(`[{"blocks":[{"type":"image","image_url":"https://media.test/a.gif","alt_text":"Festa na firma","image_width":50,"image_height":50,"is_animated":true}]}]`)})
	if err != nil {
		t.Fatal(err)
	}
	d := NewDrafts(newKBHost(app, false))
	e := &vaEnv{size: image.Pt(1000, 900)}
	e.draw = func(gtx layout.Context) { d.Layout(gtx) }
	e.until(t, "the page", func() bool { return d.findDraft(dr.ID) != nil })
	e.frame()
	var all []string
	for _, it := range aloud.Read(&e.r, e.size) {
		all = append(all, it.Name)
	}
	if !strings.Contains(strings.Join(all, "\n"), ", Festa na firma") {
		t.Errorf("the page reads %q", all)
	}
}
