package ui

import (
	"context"
	"image"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/ui/aloud"
)

// A channel joined for a while says until when over its message box, is filed with the
// others of its kind, and stays for good when asked to.
func TestTackJoinForAWhile(t *testing.T) {
	dir := os.Getenv("TACK_SHOTS")
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1100, 720), 1)
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	a := e.a
	e.openChannel(ids["deploys"])
	e.settle(300 * time.Millisecond)
	ch := ids["alertas"]
	if err := a.data.core.Leave(context.Background(), ch); err != nil {
		t.Fatal(err)
	}
	e.settle(500 * time.Millisecond)
	e.openChannel(ch)
	press := func(name string) {
		t.Helper()
		var at image.Rectangle
		e.until(name, 10*time.Second, func() bool {
			all := aloud.Read(&e.r, e.size)
			i := slices.IndexFunc(all, func(it aloud.Item) bool { return it.Kind != aloud.Text && strings.Contains(it.Name, name) })
			if i >= 0 {
				at = all[i].At
			}
			return i >= 0
		})
		e.click(at.Min.Add(at.Size().Div(2)))
		e.settle(300 * time.Millisecond)
	}
	says := func(what string) bool {
		return slices.ContainsFunc(aloud.Read(&e.r, e.size), func(it aloud.Item) bool { return strings.Contains(it.Name, what) })
	}
	press("Entrar temporariamente no canal")
	e.shotTo(t, dir, "visit-1-menu")
	press("Por 48 horas")
	e.until("the bar", 10*time.Second, func() bool { return says("Sua participação temporária termina em 2 dias") })
	e.settle(600 * time.Millisecond)
	e.shotTo(t, dir, "visit-2-bar")
	if !says("Canais temporários") {
		t.Error("its section isn't in the sidebar")
	}
	if end := time.Unix(a.data.core.TempExpiry(ch), 0); time.Until(end) < 47*time.Hour || time.Until(end) > 49*time.Hour {
		t.Errorf("it ends at %v", end)
	}
	e.setDark(true)
	e.settle(300 * time.Millisecond)
	e.shotTo(t, dir, "visit-3-dark")
	press("Quer ficar?")
	e.until("staying", 10*time.Second, func() bool { return !says("Sua participação temporária") })
	e.settle(300 * time.Millisecond)
	if says("Canais temporários") || a.data.core.TempExpiry(ch) != 0 {
		t.Errorf("for good: the section %v, until %d", says("Canais temporários"), a.data.core.TempExpiry(ch))
	}
}
