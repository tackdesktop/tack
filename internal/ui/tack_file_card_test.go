package ui

import (
	"fmt"
	"image"
	"os"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/desktop"
	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/messages"
	"github.com/some-du6e/clack/internal/ui/richview"
)

// With the pointer on it, a file's card says what a press does: here, in the app that has
// it, or in the downloads.
func TestTackFileCardAction(t *testing.T) {
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(1200, 800), 1)
	dir := os.Getenv("TACK_SHOTS")
	ch := ids["deploys"]
	e.openChannel(ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	linked := func(id, name, kind, pretty, link string) slack.File {
		return slack.File{ID: id, Name: name, Title: name, Filetype: kind, PrettyType: pretty, Mode: "external", IsExternal: true, ExternalType: "onedrive", URLPrivate: link, Permalink: link, User: demo.SelfID}
	}
	zip := slack.File{ID: "FZIP", Name: "fotos.zip", Title: "fotos.zip", Filetype: "zip", PrettyType: "Zip", Mimetype: "application/zip", Mode: "hosted", URLPrivate: "https://files.slack.com/files-pri/T-FZIP/fotos.zip", User: demo.SelfID}
	files := []struct {
		f    slack.File
		want string
	}{
		{linked("FDOC", "plano.docx", "docx", "Documento do Word", "https://contoso.sharepoint.com/a/plano.docx"), "Abrir *Documento do Word* no *SharePoint*"},
		{linked("FXLS", "metas.xlsx", "xlsx", "Planilha do Excel", "https://contoso-my.sharepoint.com/a/metas.xlsx"), "Abrir *Planilha do Excel* no *OneDrive*"},
		{linked("FWEB", "nota.odt", "odt", "ODT", "https://files.example.com/nota.odt"), "Abrir no navegador"},
		{zip, "Baixar *Zip*"},
	}
	if desktop.HasQuickLook {
		files = append(files, struct {
			f    slack.File
			want string
		}{linked("FPDF", "contrato.pdf", "pdf", "PDF", "https://contoso.sharepoint.com/a/contrato.pdf"), "Ver *PDF* no Clack"})
	}
	said := map[string]string{}
	was := richview.FileActionText
	richview.FileActionText = func(f *richtext.File) string { said[f.ID] = was(f); return said[f.ID] }
	t.Cleanup(func() { richview.FileActionText = was })
	for i, c := range files {
		ts := s.World.Receive(ch, slack.Message{User: demo.SelfID, Text: "segue", Files: []slack.File{c.f}})
		var r messages.FileRect
		e.until(c.f.Name, 15*time.Second, func() bool {
			rs := rectsOf(e.channelFiles(ch), ts)
			if len(rs) == 1 {
				r = rs[0]
			}
			return len(rs) == 1
		})
		if said[c.f.ID] != c.want {
			t.Errorf("%s: %q, want %q", c.f.Name, said[c.f.ID], c.want)
		}
		e.videoHover(image.Pt(600, 60), 50*time.Millisecond)
		e.settle(300 * time.Millisecond)
		for was := (image.Rectangle{}); r.R != was; { // the list is done going up
			was = r.R
			e.settle(150 * time.Millisecond)
			if rs := rectsOf(e.channelFiles(ch), ts); len(rs) == 1 {
				r = rs[0]
			}
		}
		idle, _ := e.pixels(t, nil)
		e.videoHover(mid(r.R), 200*time.Millisecond)
		e.settle(300 * time.Millisecond)
		over, _ := e.pixels(t, nil)
		line := image.Rect(r.R.Min.X+62, r.R.Min.Y+33, r.R.Min.X+230, r.R.Min.Y+53)
		if n := changed(idle, over, line); n < 60 {
			t.Errorf("%s: the line under the name stays, %d pixels changed", c.f.Name, n)
		}
		if dir != "" {
			e.shotTo(t, dir, fmt.Sprintf("file-%d", i))
		}
	}
}

// changed counts the pixels of r that differ.
func changed(a, b *image.RGBA, r image.Rectangle) (n int) {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
				n++
			}
		}
	}
	return n
}
