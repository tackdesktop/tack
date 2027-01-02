package ui

import (
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/widget"

	"github.com/some-du6e/clack/internal/ui/aloud"
	"github.com/some-du6e/clack/internal/ui/composer"
)

// focusName is what has the focus, in a word.
func (e *perfEnv) focusName() string {
	t := e.r.Source().FocusTag()
	switch t.(type) {
	case nil:
		return "nothing"
	case *composer.Editor:
		return "message field"
	case *sbKbTag:
		return "sidebar"
	case *widget.Clickable:
		_, at, _ := e.r.Source().AreaBounds(t)
		for _, it := range aloud.Read(&e.r, e.size) {
			if it.At == at && it.Name != "" {
				name, _, _ := strings.Cut(it.Name, "\n")
				return name
			}
		}
		return fmt.Sprint("a button at ", at)
	}
	return strings.TrimPrefix(fmt.Sprintf("%T", t), "*")
}

// goKey presses k and lets the window follow.
func (e *perfEnv) goKey(k key.Name, m key.Modifiers) {
	if k == key.NameTab {
		e.tabKey(m)
	} else {
		e.press(k, m)
	}
	for range 3 {
		e.frame()
	}
}

// F6 goes through the sections of the window and each takes the focus where it was;
// Tab goes round the one it is in, with a toolbar, the tabs and a list for one stop
// each, and the arrows go through those.
func TestTackSections(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1280, 800), 1)
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	e.openChannel(ids["engenharia-geral"])
	e.settle(500 * time.Millisecond)
	at := func(sec, name string) {
		t.Helper()
		if got := e.focusName(); e.a.nav.at != sec || got != name {
			t.Errorf("the focus is at %q of %q, want %q of %q", got, e.a.nav.at, name, sec)
		}
	}
	at(secPrimary, "message field")
	for _, s := range [][2]string{{secStrip, "Criar novo"}, {secTop, "Voltar no histórico"}, {secSwitcher, "Workspaces"}, {secRail, "Início"}, {secSidebar, "sidebar"}, {secPrimary, "message field"}} {
		e.goKey(key.NameF6, 0)
		at(s[0], s[1])
	}
	e.goKey(key.NameF6, key.ModShift)
	at(secSidebar, "sidebar")
	e.goKey(key.NameF6, key.ModShift)
	at(secRail, "Início")

	// the tabs: one stop, and the arrows end at their ends
	e.goKey(key.NameUpArrow, 0)
	at(secRail, "Início")
	e.goKey(key.NameDownArrow, 0)
	e.goKey(key.NameDownArrow, 0)
	third := e.focusName()
	e.goKey(key.NameEnd, 0)
	at(secRail, "Mais")
	e.goKey(key.NameDownArrow, 0)
	at(secRail, "Mais")
	e.goKey(key.NameHome, 0)
	at(secRail, "Início")
	e.goKey(key.NameDownArrow, 0)
	e.goKey(key.NameDownArrow, 0)
	if third == "Início" || e.focusName() != third {
		t.Errorf("down twice is %q, and then %q", third, e.focusName())
	}
	e.goKey(key.NameTab, 0)
	at(secRail, third) // it is the only stop there
	e.goKey(key.NameF6, 0)
	at(secSidebar, "sidebar")
	e.goKey(key.NameF6, key.ModShift)
	at(secRail, third) // where it was

	// the sidebar: the filter, the list for one, the edge, and round
	e.goKey(key.NameF6, 0)
	var got []string
	for range 12 {
		e.goKey(key.NameTab, 0)
		if e.a.nav.at != secSidebar {
			t.Fatalf("Tab left the sidebar for %q", e.a.nav.at)
		}
		got = append(got, e.focusName())
		if e.focusName() == "sidebar" {
			break
		}
	}
	if len(got) > 8 || got[len(got)-1] != "sidebar" {
		t.Errorf("the sidebar's stops: %q", got)
	}

	// the conversation: after the field its tools, before it the formatting
	e.goKey(key.NameF6, 0)
	at(secPrimary, "message field")
	e.goKey(key.NameTab, key.ModShift)
	at(secPrimary, "Negrito")
	e.goKey(key.NameRightArrow, 0)
	at(secPrimary, "Itálico")
	e.goKey(key.NameTab, 0)
	at(secPrimary, "message field")
	e.goKey(key.NameTab, 0)
	at(secPrimary, "Anexar")
	e.goKey(key.NameTab, key.ModShift)
	e.goKey(key.NameTab, key.ModShift)
	at(secPrimary, "Itálico")

	// round and round: it says how to leave
	for i := 0; i < 200 && !e.a.overlayOpen(); i++ {
		e.goKey(key.NameTab, 0)
	}
	if !e.a.overlayOpen() {
		t.Error("nothing says how to go to another section")
	}
}

// pixels is how many of the window's pixels differ from was.
func (e *perfEnv) pixels(t *testing.T, was *image.RGBA) (*image.RGBA, int) {
	t.Helper()
	img := image.NewRGBA(image.Rectangle{Max: e.size})
	if err := e.gpu.Screenshot(img); err != nil {
		t.Fatal(err)
	}
	n := 0
	for i := 0; was != nil && i < len(img.Pix); i += 4 {
		for k := range 3 {
			if d := int(img.Pix[i+k]) - int(was.Pix[i+k]); d > 12 || d < -12 {
				n++
				break
			}
		}
	}
	return img, n
}

// Wherever Tab gets to on a page, something shows that the focus is there.
func TestTackFocusIsSeen(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1280, 800), 1)
	if e.gpu == nil {
		t.Skip("no GPU")
	}
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	for _, page := range []string{"c/" + ids["engenharia-geral"], "dms", "activity", "threads", "unreads", "later", "files", "directories", "huddles", "calendar", "search?q=deploy"} {
		e.a.Navigate(page)
		e.a.nav.told = true
		e.settle(900 * time.Millisecond)
		seen := map[event.Tag]bool{}
		for range 70 {
			for range 10 { // there isn't always one
				if e.a.nav.at == secPrimary && len(seen) > 0 {
					break
				}
				e.goKey(key.NameF6, 0)
				if e.a.nav.at == secPrimary {
					break
				}
			}
			f := e.r.Source().FocusTag()
			if f == nil || seen[f] {
				break
			}
			seen[f] = true
			if _, ok := f.(*composer.Editor); !ok { // a caret blinks
				name := e.focusName()
				with, _ := e.pixels(t, nil)
				e.r.Source().Execute(key.FocusCmd{})
				e.a.notePress()
				e.frame()
				e.frame()
				_, n := e.pixels(t, with)
				e.r.Source().Execute(key.FocusCmd{Tag: f})
				e.a.kbMode = true
				e.frame()
				e.frame()
				if n < 20 {
					_, at, _ := e.r.Source().AreaBounds(f)
					t.Errorf("%s: nothing shows that the focus is at %q, %v", page, name, at)
				}
			}
			e.goKey(key.NameTab, 0)
		}
		t.Logf("%s: %d stops", page, len(seen))
	}
}
