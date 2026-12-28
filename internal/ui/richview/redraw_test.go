package richview

import (
	"strings"
	"testing"

	"gioui.org/op"

	"github.com/some-du6e/clack/internal/ui/theme/pixeltest"
)

// A frame keeps what a message drew in it. One message in two places of a
// frame at two widths (Activity's list and the conversation beside it), or let
// go of before the frame is shown again (quiet.go), was recorded over what the
// frame had already called, and the renderer read halfway into another
// operation: "index out of range [0] with length 0", and Tack closed.
func TestRedrawKeepsTheFrame(t *testing.T) {
	win, err := pixeltest.NewWindow(600, 400)
	if err != nil {
		t.Skipf("no renderer here: %v", err)
	}
	defer win.Release()
	st := newTestStyle()
	doc := kitDoc(t, `[{"type":"section","text":{"type":"mrkdwn","text":"`+strings.Repeat("*uma* frase `com` <https://contoso.example|link> ", 12)+`"}},{"type":"divider"},{"type":"section","text":{"type":"mrkdwn","text":"fim"}}]`)
	// more contents, and widths: a buffer read halfway isn't always a panic
	t.Run("changed", func(t *testing.T) {
		kinds := []string{`{"type":"divider"}`, `{"type":"section","text":{"type":"mrkdwn","text":"` + strings.Repeat("*uma* `com` <https://contoso.example|link> ", 5) + `"}}`,
			`{"type":"context","elements":[{"type":"mrkdwn","text":"rodapé"}]}`, `{"type":"header","text":{"type":"plain_text","text":"T"}}`}
		mk := func(i int) string {
			return "[" + kinds[i%4] + "," + kinds[(i/4)%4] + "," + kinds[(i/16)%4] + "]"
		}
		for n := range 60 {
			v, ops := New(kitDoc(t, mk(n)), Options{}), new(op.Ops)
			v.Layout(testGtx(ops, 60+n*7%500), st, nil)
			v.Set(kitDoc(t, mk(n*31+7)), Options{})
			v.Layout(testGtx(ops, 60+n*53%500), st, nil)
			if err := win.Frame(ops); err != nil {
				t.Error(err)
			}
		}
	})
	for name, again := range map[string]func(v *View, ops *op.Ops){
		"wider":      func(v *View, ops *op.Ops) { v.Layout(testGtx(ops, 590), st, nil) },
		"narrower":   func(v *View, ops *op.Ops) { v.Layout(testGtx(ops, 90), st, nil) },
		"let go of":  func(v *View, _ *op.Ops) { v.Release() },
		"back again": func(v *View, _ *op.Ops) { v.Release(); v.Layout(testGtx(new(op.Ops), 90), st, nil) },
	} {
		t.Run(name, func(t *testing.T) {
			v := New(doc, Options{})
			ops := new(op.Ops)
			v.Layout(testGtx(ops, 300), st, nil)
			again(v, ops)
			if err := win.Frame(ops); err != nil {
				t.Error(err)
			}
		})
	}
}
