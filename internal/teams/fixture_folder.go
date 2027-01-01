package teams

import (
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/demo"
)

// madeUpFolder is a folder of the made up tenant's channels, all alike.
func madeUpFolder(id, words string) (list []FolderEntry) {
	notes, design := say("Meeting notes", "Atas"), say("Architecture", "Arquitetura")
	year := notes + "/2026"
	for i, x := range []struct {
		in, name string
		inside   int // a folder's; 0 for a file
	}{
		{"", design, 2}, {"", notes, 2}, {notes, "2026", 2},
		{"", say("Budget.xlsx", "Orçamento.xlsx"), 0}, {"", say("Roadmap.pdf", "Roteiro.pdf"), 0}, {"", say("Welcome.docx", "Boas-vindas.docx"), 0},
		{design, say("Overview.pptx", "Visão geral.pptx"), 0}, {design, say("Queues.pdf", "Filas.pdf"), 0},
		{notes, say("Template.docx", "Modelo.docx"), 0},
		{year, say("Planning.docx", "Planejamento.docx"), 0}, {year, say("Retrospective.docx", "Retrospectiva.docx"), 0},
	} {
		below := id == "" || x.in == id || strings.HasPrefix(x.in, id+"/")
		if words == "" && x.in != id || !below || !strings.Contains(strings.ToLower(x.name), strings.ToLower(words)) {
			continue
		}
		at := strings.TrimPrefix(x.in+"/"+x.name, "/")
		it := driveItem{ID: at, Name: x.name, Web: "https://contoso.example/" + slug(at), Changed: time.Now().AddDate(0, 0, -3*i)}
		if x.inside > 0 {
			it.Folder = new(struct{})
		}
		f, _ := it.file()
		f.User = demo.SelfID
		list = append(list, FolderEntry{ID: at, Folder: x.inside > 0, Inside: x.inside, Below: x.in != id, File: f})
	}
	return list
}
