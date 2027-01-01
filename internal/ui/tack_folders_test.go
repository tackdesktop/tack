package ui

import (
	"image"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// A channel's folders are in its files tab, and open there.
func TestTackChannelFolders(t *testing.T) {
	dir := os.Getenv("FOLDERS_SHOTS_DIR")
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1200, 800), 1)
	a, ch := e.a, ids["engenharia-geral"]
	if ch == "" {
		t.Fatalf("no such channel in %v", ids)
	}
	e.openChannel(ch)
	e.until("the files tab", 10*time.Second, func() bool {
		tabs := a.channelTabs(ch)
		i := slices.IndexFunc(tabs, isFilesTab)
		if i > 0 {
			a.selectChannelTab(ch, i, tabs[i])
		}
		return i > 0
	})
	shows := func(what string, words ...string) {
		t.Helper()
		drawn := ""
		defer func() {
			if t.Failed() {
				t.Log(drawn)
			}
		}()
		e.until(what, 10*time.Second, func() bool {
			drawn = "|" + strings.Join(e.drawnFrame(), "|") + "|"
			for _, w := range words {
				if !strings.Contains(drawn, "|"+w+"|") {
					return false
				}
			}
			return true
		})
		if dir != "" {
			e.settle(300 * time.Millisecond)
			e.shotTo(t, dir, strings.ReplaceAll(what, " ", "-"))
		}
	}
	shows("the tab", "Pastas", "Mídia")
	v := a.filesTab(ch)
	v.ShowFolders()
	shows("the channel's folder", "engenharia-geral", "Atas", "Arquitetura", "2 itens", "Orçamento.xlsx")
	if !v.OpenInFolder("Atas") {
		t.Fatal("no such folder")
	}
	shows("a folder in it", "Atas", "2026", "Modelo.docx")
	if !v.OpenInFolder("2026") {
		t.Fatal("no such folder")
	}
	shows("the last one", "Atas", "2026", "Planejamento.docx")
	for _, im := range []string{"D", "G"} {
		for name, id := range ids {
			if strings.HasPrefix(id, im) && a.data.core.HasFolder(id) {
				t.Errorf("%s has folders", name)
			}
		}
	}
}
