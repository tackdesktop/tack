package ui

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/imgcache"
	"github.com/some-du6e/clack/internal/slack"
)

// drawnPage is a page w x h: its top edge red, its foot green, lines of text between them.
func drawnPage(t *testing.T, w, h int) []byte {
	t.Helper()
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	fill := func(x0, y0, x1, y1 int, c color.RGBA) {
		draw.Draw(m, image.Rect(x0, y0, x1, y1), image.NewUniform(c), image.Point{}, draw.Src)
	}
	fill(0, 0, w, h, color.RGBA{255, 255, 255, 255})
	fill(0, 0, w, h/40, color.RGBA{200, 30, 30, 255})
	fill(0, h-h/40, w, h, color.RGBA{30, 160, 60, 255})
	fill(w/10, h/14, w*6/10, h/14+h/40, color.RGBA{40, 40, 60, 255})
	for i := range 24 {
		y := h/7 + i*h/32
		fill(w/10, y, w*9/10-(i*37%5)*w/20, y+h/110, color.RGBA{150, 150, 160, 255})
	}
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// The only document of a message has its first page in its card, from its top down, as in Slack;
// of several, each is its name. When there is no page to be seen, the card is as it was. With
// TACK_SHOTS they are drawn.
func TestTackFirstPage(t *testing.T) {
	shots := os.Getenv("TACK_SHOTS")
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(2200, 1900), 2)
	e.a.th.Images.(*imgcache.Cache).SetFetcher(func(ctx context.Context, raw string) ([]byte, error) {
		switch {
		case strings.HasSuffix(raw, "/page"):
			return drawnPage(t, 905, 1280), nil
		case strings.HasSuffix(raw, "/slide"):
			return drawnPage(t, 1280, 720), nil
		}
		return s.Fetch(ctx, raw)
	})
	ch, ana := ids["deploys"], ""
	for _, u := range s.WS.Users {
		if u.RealName == "Ana Modelo" {
			ana = u.ID
		}
	}
	doc := func(id, name, kind, page string) slack.File {
		at := "https://contoso.sharepoint.com/sites/time/Docs/" + name
		return slack.File{ID: id, Name: name, Title: name, Filetype: kind, PrettyType: strings.ToUpper(kind), Mode: "external", IsExternal: true,
			ExternalType: "onedrive", URLPrivate: at, Permalink: at, ThumbPDF: page, User: ana}
	}
	both := s.World.Receive(ch, slack.Message{User: ana, Text: "As duas versões:", Files: []slack.File{
		doc("FA", "Plano.docx", "docx", "https://pictures.example/page"), doc("FB", "Plano.pdf", "pdf", "https://pictures.example/page")}})
	slide := s.World.Receive(ch, slack.Message{User: ana, Text: "A apresentação:", Files: []slack.File{doc("FC", "Resultados.pptx", "pptx", "https://pictures.example/slide")}})
	one := s.World.Receive(ch, slack.Message{User: ana, Text: "O plano:", Files: []slack.File{doc("FD", "Plano de entrega.docx", "docx", "https://pictures.example/page")}})
	e.openChannel(ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	card := func(ts string, n int) (r image.Rectangle) {
		t.Helper()
		e.until("the card", 15*time.Second, func() bool {
			rs := rectsOf(e.channelFiles(ch), ts)
			if len(rs) == n {
				r = rs[0].R
			}
			return len(rs) == n
		})
		return r
	}
	if r := card(both, 2); r.Dy() != 2*62 {
		t.Errorf("each of two documents is %v tall", r.Dy())
	}
	if r := card(slide, 1); r.Dy() != 2*262 {
		t.Errorf("a presentation alone is %v tall", r.Dy())
	}
	r := card(one, 1)
	if r.Dy() != 2*262 || r.Dx() != 2*426 {
		t.Errorf("a document alone is %v", r.Size())
	}
	at := func(x, y int) color.RGBA {
		img := image.NewRGBA(image.Rectangle{Max: e.size})
		if err := e.gpu.Screenshot(img); err != nil {
			t.Fatal(err)
		}
		return img.RGBAAt(x, y)
	}
	if e.gpu != nil {
		red := func(c color.RGBA) bool { return c.R > 150 && c.G < 90 && c.B < 90 }
		e.until("the page", 15*time.Second, func() bool { return red(at(r.Min.X+r.Dx()/2, r.Min.Y+2*64)) })
		if c := at(r.Min.X+r.Dx()/2, r.Max.Y-2*4); int(c.G) > int(c.R)+40 { // its foot is out of sight
			t.Errorf("the whole page is in the card: %v", c)
		}
	}
	for _, dark := range []bool{false, true} {
		e.setDark(dark)
		e.settle(700 * time.Millisecond)
		e.shotTo(t, shots, "first-page"+map[bool]string{true: "-dark"}[dark])
	}
	e.setDark(false)

	s.World.Change(ch, one, func(m *slack.Message) {
		m.Files = []slack.File{doc("FD", "Plano de entrega.docx", "docx", "")}
	})
	e.until("the card without a page", 15*time.Second, func() bool { return card(one, 1).Dy() == 2*62 })
}
