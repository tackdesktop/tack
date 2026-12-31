package teams

import (
	"strconv"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/slack"
)

// fixtureDocs are the made-up organization's documents, as findDocs has them.
func fixtureDocs(words string, mine bool) ([]slack.File, bool) {
	var out []slack.File
	for i, d := range []struct {
		name string
		ago  time.Duration
		mine bool
	}{
		{"Plano do trimestre.docx", 5 * time.Hour, true}, {"Metas 2027.xlsx", 28 * time.Hour, true}, {"Encontro do time.pptx", 3 * 24 * time.Hour, true},
		{"Guia de componentes.pdf", 6 * 24 * time.Hour, false}, {"Cálculo de frete.docx", 9 * 24 * time.Hour, true}, {"Pesquisa com clientes.docx", 16 * 24 * time.Hour, false},
	} {
		if mine && !d.mine {
			continue
		}
		all := true
		for _, w := range strings.Fields(strings.ToLower(words)) {
			all = all && strings.Contains(strings.ToLower(d.name), w)
		}
		it := driveItem{ID: "doc" + strconv.Itoa(i), Name: d.name, Web: "https://contoso.example/" + strconv.Itoa(i), Changed: time.Now().Add(-d.ago)}
		if f, ok := it.file(); ok && all {
			if d.mine {
				f.User = demo.SelfID
			}
			out = append(out, f)
		}
	}
	return out, false
}
