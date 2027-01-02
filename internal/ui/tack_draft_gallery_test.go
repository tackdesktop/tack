package ui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"github.com/some-du6e/clack/internal/fakeslack"
	"github.com/some-du6e/clack/internal/ui/aloud"
)

// The files of a draft: the videos come before the others, each goes where it is dragged,
// and the keyboard opens one and takes it out.
func TestTackDraftGallery(t *testing.T) {
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(1100, 760), 1)
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	dir := os.Getenv("TACK_SHOTS")
	ch := ids["deploys"]
	e.openChannel(ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	c := e.channelComposer(ch)
	picture := func(col color.NRGBA) []byte {
		im := image.NewNRGBA(image.Rect(0, 0, 64, 64))
		for i := range im.Pix {
			im.Pix[i] = []uint8{col.R, col.G, col.B, 255}[i%4]
		}
		var b bytes.Buffer
		if err := png.Encode(&b, im); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	e.typeText("segue")
	c.AttachFile("azul.png", picture(color.NRGBA{R: 40, G: 90, B: 200}))
	c.AttachFile("plano.pdf", []byte("%PDF-1.4"))
	c.AttachFile("verde.png", picture(color.NRGBA{R: 30, G: 160, B: 90}))
	c.AttachFile("tela.mp4", []byte("a video"))

	files := func() (names []string) {
		for _, d := range s.FS.KeptDrafts() {
			if strings.Contains(string(d.Destinations), ch) {
				for _, id := range d.FileIDs {
					f, _ := s.FS.File(id)
					names = append(names, f.Name)
				}
			}
		}
		return names
	}
	saved := func(want ...string) {
		t.Helper()
		e.until("the draft with "+strings.Join(want, ", "), 15*time.Second, func() bool { return slices.Equal(files(), want) })
	}
	saved("azul.png", "plano.pdf", "verde.png", "tela.mp4")
	e.settle(300 * time.Millisecond)

	// where the x of each is says where its tile is
	tile := func(name string) image.Rectangle {
		t.Helper()
		for _, it := range aloud.Read(&e.r, e.size) {
			if strings.HasPrefix(it.Name, "Remover arquivo") && strings.HasSuffix(it.Name, name) {
				return it.At
			}
		}
		t.Fatalf("no tile of %s", name)
		return image.Rectangle{}
	}
	order := func() []string {
		ns := []string{"azul.png", "plano.pdf", "verde.png", "tela.mp4"}
		slices.SortFunc(ns, func(a, b string) int { return tile(a).Min.X - tile(b).Min.X })
		return ns
	}
	if got := order(); !slices.Equal(got, []string{"tela.mp4", "azul.png", "plano.pdf", "verde.png"}) {
		t.Errorf("shown as %v", got)
	}
	shot := func(what string) {
		if dir != "" {
			e.shotTo(t, dir, "draft-gallery"+what)
		}
	}
	shot("")

	in := func(name string) f32.Point { // in the tile, under its x
		r := tile(name)
		return f32.Pt(float32(r.Min.X-20), float32(r.Max.Y+20))
	}
	escape := false // before it is let go
	drag := func(from, to string, off f32.Point, what string) {
		t.Helper()
		a, b := in(from), in(to).Add(off)
		at := func(k pointer.Kind, p f32.Point, bs pointer.Buttons) {
			e.r.Queue(pointer.Event{Kind: k, Source: pointer.Mouse, Position: p, Buttons: bs})
			e.frame()
		}
		at(pointer.Move, a, 0)
		at(pointer.Press, a, pointer.ButtonPrimary)
		for i := 1; i <= 4; i++ {
			at(pointer.Move, a.Add(b.Sub(a).Mul(float32(i)/4)), pointer.ButtonPrimary)
		}
		e.settle(250 * time.Millisecond)
		shot(what)
		if escape {
			e.press(key.NameEscape, 0)
			shot(what + "-after")
			e.typeText("!") // the field keeps the focus
		}
		at(pointer.Release, b, 0)
		e.settle(100 * time.Millisecond)
	}
	drag("verde.png", "azul.png", f32.Point{}, "-left")
	saved("verde.png", "azul.png", "plano.pdf", "tela.mp4")
	drag("verde.png", "plano.pdf", f32.Point{}, "-right")
	saved("azul.png", "plano.pdf", "verde.png", "tela.mp4")
	drag("plano.pdf", "azul.png", f32.Pt(0, -200), "-nowhere") // let go over nothing
	drag("plano.pdf", "tela.mp4", f32.Point{}, "-video")       // a video is no place for it
	escape = true
	drag("plano.pdf", "azul.png", f32.Point{}, "-escape")
	escape = false
	if got := c.DocText(); got != "segue!" {
		t.Errorf("Escape took the focus from the field, which has %q", got)
	}
	e.press(key.NameDeleteBackward, 0)
	e.settle(600 * time.Millisecond)
	saved("azul.png", "plano.pdf", "verde.png", "tela.mp4")
	if len(e.a.overlays) != 0 {
		t.Fatal("a drag opened the picture")
	}

	// the keyboard: Tab goes from the field to the tiles, Enter opens a picture, and Delete
	// takes it out and goes on to another
	said := func() string {
		for _, it := range aloud.Read(&e.r, e.size) {
			if it.Focused {
				return it.Name
			}
		}
		return ""
	}
	e.press(key.NameTab, 0)
	if got := said(); got != "Remover arquivo, tela.mp4" {
		t.Errorf("Tab goes to %q", got)
	}
	e.press(key.NameTab, 0)
	if got := said(); got != "Ver prévia da imagem, azul.png" {
		t.Errorf("and then to %q", got)
	}
	shot("-focus")
	e.press(key.NameReturn, 0)
	e.until("the picture", 5*time.Second, func() bool { return len(e.a.overlays) == 1 })
	e.press(key.NameEscape, 0)
	e.until("it shut", 5*time.Second, func() bool { return len(e.a.overlays) == 0 })
	e.settle(200 * time.Millisecond)
	if got := said(); got != "Ver prévia da imagem, azul.png" {
		t.Errorf("the focus is back on %q", got)
	}
	e.press(key.NameDeleteBackward, 0)
	saved("plano.pdf", "verde.png", "tela.mp4")
	e.settle(100 * time.Millisecond)
	if got := said(); got != "Remover arquivo, plano.pdf" {
		t.Errorf("after it, the focus is on %q", got)
	}
	for range 3 {
		e.press(key.NameDeleteForward, 0)
		e.settle(100 * time.Millisecond)
	}
	if n := c.Attached(); n != 0 {
		t.Errorf("%d files are left", n)
	}
	e.typeText(", sem nada")
	e.settle(100 * time.Millisecond)
	e.until("the field with the focus", 10*time.Second, func() bool {
		return slices.ContainsFunc(s.FS.KeptDrafts(), func(d fakeslack.Draft) bool { return strings.Contains(string(d.Blocks), "segue, sem nada") })
	})
}
