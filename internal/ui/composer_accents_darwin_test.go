//go:build darwin && cgo

package ui

import (
	"strings"
	"testing"
	"time"

	"gioui.org/app/cocoatest"

	"github.com/some-du6e/clack/internal/ui/composer"
)

// TestMacComposerAccents types accents with the keyboard's own dead keys in
// App.Run's window on a real macOS desktop (CLACK_MACOS_WINDOW_TESTS=1), on
// the layouts whose ' is one: AppKit composes them, so this is what a
// person's typing goes through.
func TestMacComposerAccents(t *testing.T) {
	if !macWindowTests {
		t.Skip("CLACK_MACOS_WINDOW_TESTS not set")
	}
	var layout string
	onMain(func() { layout = cocoatest.KeyboardLayout() })
	if !strings.HasSuffix(layout, ".Brazilian-Pro") && !strings.HasSuffix(layout, ".USInternational-PC") {
		t.Skipf("' is no dead key on %s", layout)
	}
	t.Setenv("CLACK_INSPECT", "")
	ma := runMacBoundsApp(t, nil)
	defer ma.quit(t, true)
	onMain(func() { cocoatest.OrderFront(ma.view) })
	ma.until(t, "the key window", func() bool { return ma.state().Key })
	var ed *composer.Editor
	ma.until(t, "the channel composer", func() bool {
		ma.onUI(t, func() {
			ch, ok := strings.CutPrefix(string(ma.a.router.Current()), "c/")
			if !ok {
				return
			}
			if cv := ma.a.convos[ch+"/"]; cv != nil && cv.comp != nil && !cv.compRect.Empty() {
				if cb, ok := cv.comp.(composerBox); ok {
					ed, _ = cb.FocusTag().(*composer.Editor)
					cb.Focus()
				}
			}
		})
		return ed != nil
	})
	time.Sleep(time.Second) // the focus request's frame
	const quote, grave, six, a, c, d, e, o, space = 0x27, 0x32, 0x16, 0x00, 0x08, 0x02, 0x0E, 0x1F, 0x31
	type press struct{ code, mods int }
	for _, w := range []struct {
		want string
		keys []press
	}{
		{"é", []press{{quote, 0}, {e, 0}}},
		{"oçã", []press{{o, 0}, {quote, 0}, {c, 0}, {grave, cocoatest.Shift}, {a, 0}}},
		{"cê", []press{{c, 0}, {six, cocoatest.Shift}, {e, 0}}},
		{"dà", []press{{d, 0}, {grave, 0}, {a, 0}}},
		{"d’", []press{{d, 0}, {quote, 0}, {space, 0}}}, // the quote by itself, curly as ever
	} {
		ma.onUI(t, func() { ed.SetDoc(composer.NewDoc()) })
		time.Sleep(200 * time.Millisecond)
		for _, k := range w.keys {
			onMain(func() { cocoatest.TypeKey(k.code, k.mods == cocoatest.Shift) })
			time.Sleep(120 * time.Millisecond) // frames between the keys, as a person's
		}
		var got string
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end) && got != w.want; time.Sleep(20 * time.Millisecond) {
			ma.onUI(t, func() { got = ed.Doc().Text() })
		}
		if got != w.want {
			t.Errorf("%s: got %q, want %q", layout, got, w.want)
		} else {
			t.Logf("%s: %q", layout, got)
		}
	}
}
