package ui

import (
	"image"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/richtext"
)

// What only Teams writes is read as Slack would have it: a table, a title, a
// message forwarded, a clip, a voice message, an announcement, several people
// brought in at once. With TACK_INLINE_SHOTS_DIR each is drawn.
func TestTackKinds(t *testing.T) {
	e, s, _ := tackWindow(t, "pt-BR", image.Pt(1440, 1000), 1)
	dir := os.Getenv("TACK_INLINE_SHOTS_DIR")
	c := e.a.Core()
	named := func(name string) string {
		t.Helper()
		for _, id := range c.S.ConvIDs() {
			cv, _ := c.Conv(id)
			if u, ok := c.User(cv.User); ok && cv.Kind == "im" && strings.HasPrefix(u.RealName, name) || cv.Name == name {
				return id
			}
		}
		for _, v := range s.WS.Convs {
			if strings.Contains(v.Name, name) {
				return v.ID
			}
		}
		t.Fatalf("no conversation %q", name)
		return ""
	}
	said := func(ch string) string {
		out := ""
		for i := range c.S.Timeline(ch).Msgs {
			m, _ := c.StoredMessage(ch, c.S.Timeline(ch).Msgs[i].TS)
			out += " " + m.Subtype + " " + richtext.PlainText(m.Doc)
			for _, b := range m.Doc.Blocks {
				if b.File != nil {
					out += " " + b.File.Title
				}
				if b.Att != nil {
					for _, sp := range b.Att.Context { // where a forwarded one was
						out += sp.Text
					}
				}
			}
		}
		return out
	}
	for _, k := range []struct {
		shot, conv string
		words      []string
	}{
		{"table", "deploys", []string{"Tempo de resposta", "Antes", "340 ms", "Medido por 30 minutos."}},
		{"announcement", "regras-de-negocio", []string{"Nova regra de cupom", "O que muda na troca"}},
		{"forward", "Bruno", []string{"Você viu isto?", "Vi conexão esgotada", "Publicado em"}},
		{"clip", "Elisa", []string{"Gravei a tela nova", "Clipe de vídeo", "Mensagem de voz"}},
		{"meeting", "vendas-geral", []string{"Proposta para o segundo semestre", "Fechamento da semana", "Amanhã, ", "Toda semana"}},
		{"people", "App da loja", []string{"channel_join"}},
	} {
		ch := named(k.conv)
		e.openChannel(ch)
		e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
		e.settle(700 * time.Millisecond)
		words := said(ch)
		for _, w := range k.words {
			if !strings.Contains(words, w) {
				t.Errorf("%s: no %q in %s", k.shot, w, words)
			}
		}
		for _, w := range []string{"Video-Clip", "cartão de aplicativo", "Posted in"} {
			if strings.Contains(words, w) {
				t.Errorf("%s: %q is there", k.shot, w)
			}
		}
		if dir != "" {
			e.shotTo(t, dir, "kind-"+k.shot)
		}
	}
}
