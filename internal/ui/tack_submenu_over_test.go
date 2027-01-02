package ui

import (
	"image"
	"os"
	"testing"
	"time"

	"gioui.org/io/pointer"

	"github.com/some-du6e/clack/internal/ui/aloud"
	"github.com/some-du6e/clack/internal/ui/popups"
)

// In a window with no room beside a menu its submenu opens over it, and a screen reader has
// each row by its own name.
func TestTackSubmenuOverItsMenu(t *testing.T) {
	o, ids := ownAt(t, "deploys", "App da loja")
	a, ch := o.a, ids["App da loja"]
	o.size = image.Pt(700, 600)
	o.both("", 500*time.Millisecond, nil)
	tl := a.data.core.S.Timeline(ch).Msgs
	m, _ := a.data.core.StoredMessage(ch, tl[len(tl)-1].TS)
	a.inWindow(o.w, func() {
		a.ShowOverlay(popups.NewMessageContextMenu(a, image.Pt(180, 180), m, popups.InChannel, popups.MessageMenuOpts{}))
	})
	o.both("", 300*time.Millisecond, nil)
	all := func() (names []string) {
		for _, it := range aloud.Read(&o.own, o.size) {
			names = append(names, it.Name)
		}
		return names
	}
	r, ok := o.reads("Adicionar um lembrete, M")
	if !ok {
		t.Fatalf("the menu has %q", all())
	}
	o.pointer(pointer.Move, r.Min.Add(image.Pt(70, 14)), 0, 0)
	o.both("", 600*time.Millisecond, nil)
	o.shot(os.Getenv("TACK_SHOTS"), "submenu-over")
	for _, n := range []string{"Adicionar um lembrete", "Copiar mensagem", "Em 30 min", "Em 1 hora", "Em 3 horas", "Amanhã às 9h", "Segunda-feira às 9h", "Personalizado…"} {
		if _, ok := o.reads(n); !ok {
			t.Errorf("no %q in %q", n, all())
			break
		}
	}
}
