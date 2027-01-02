package ui

import (
	"image"
	"os"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"

	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/popups"
)

// Cells pasted from a sheet wait under the text as a tile, which opens them whole, and go as
// a table of the message.
func TestTackPasteTable(t *testing.T) {
	for _, dark := range []bool{false, true} {
		e, _, ids := tackWindow(t, "pt-BR", image.Pt(1100, 760), 1)
		if dark {
			e.setDark(true)
		}
		dir, name := os.Getenv("TACK_SHOTS"), "paste-table"
		if dark {
			name += "-dark"
		}
		shot := func(what string) {
			if dir != "" {
				e.settle(200 * time.Millisecond)
				e.shotTo(t, dir, name+what)
			}
		}
		ch := ids["deploys"]
		e.openChannel(ch)
		e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
		c := e.channelComposer(ch)
		e.typeText("Os tempos de hoje:")
		c.PasteText("Rota\tTempo\tSituação\nbusca\t340 ms\tem análise\ncarrinho\t120 ms\tnormal\n")
		e.settle(300 * time.Millisecond)
		if e.a.toast.linkDo == nil || !strings.HasPrefix(e.a.toast.text, "Tabela adicionada") {
			t.Fatalf("the toast says %q", e.a.toast.text)
		}
		r := e.a.convos[ch+"/"].compRect
		tile := image.Pt(r.Min.X+60, r.Max.Y-90)
		e.move(f32.Pt(float32(tile.X), float32(tile.Y)))
		shot("")
		e.click(tile)
		e.settle(300 * time.Millisecond)
		if _, ok := topOverlay[*popups.Modal](e.a); !ok {
			t.Fatal("a click on the tile opened nothing")
		}
		shot("-open")
		e.press(key.NameEscape, 0)
		e.until("the dialog shut", 5*time.Second, func() bool { _, ok := topOverlay[*popups.Modal](e.a); return !ok })

		n := e.loadedMessages(ch)
		e.press(key.NameReturn, 0) // the field has the focus still
		e.until("it sent", 10*time.Second, func() bool { return e.loadedMessages(ch) > n })
		e.settle(500 * time.Millisecond)
		tl := e.a.data.core.S.Timeline(ch)
		last := tl.Msgs[len(tl.Msgs)-1]
		if slack.TableOf(last.Blocks) == nil || !strings.Contains(string(last.Blocks), "Os tempos de hoje:") {
			t.Errorf("sent %s", last.Blocks)
		}
		shot("-sent")

		// with a file, and no words
		c = e.channelComposer(ch)
		c.PasteText("Rota\tTempo\nbusca\t340 ms\n")
		c.AttachFile("medidas.csv", []byte("busca;340"))
		e.until("the file is up", 10*time.Second, func() bool { return c.Attached() == 1 })
		e.settle(300 * time.Millisecond)
		n = e.loadedMessages(ch)
		e.press(key.NameReturn, 0)
		e.until("both sent", 10*time.Second, func() bool { return e.loadedMessages(ch) > n })
		e.settle(500 * time.Millisecond)
		tl = e.a.data.core.S.Timeline(ch)
		if last = tl.Msgs[len(tl.Msgs)-1]; slack.TableOf(last.Blocks) == nil || len(last.Files) != 1 || strings.Contains(c.DocText(), "busca") {
			t.Errorf("sent %d files with %s", len(last.Files), last.Blocks)
		}
		shot("-sent-with-a-file")
		e.shutdown()
	}
}
