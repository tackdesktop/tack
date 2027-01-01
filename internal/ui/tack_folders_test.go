package ui

import (
	"context"
	"errors"
	"image"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	tcore "github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/slack"
)

// A channel's folders are in its files tab, and open there.
func TestTackChannelFolders(t *testing.T) {
	dir := os.Getenv("FOLDERS_SHOTS_DIR")
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(1200, 800), 1)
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
		e.until(what, 30*time.Second, func() bool {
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
	s.World.Receive(ch, slack.Message{User: ids["Ana Modelo"], Files: []slack.File{{ID: "FNEW", Name: "Chegou agora.pdf", Title: "Chegou agora.pdf", Filetype: "pdf", Mimetype: "application/pdf", Size: 2048}}})
	shows("one that came meanwhile", "Chegou agora.pdf")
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

	// one that doesn't open says so, with a way to try again
	core := a.data.core
	read := core.Folder
	core.Folder = func(context.Context, tcore.FolderAsk) ([]tcore.FolderEntry, string, string, error) {
		return nil, "", "", errors.New("no")
	}
	v.ShowFolders()
	v.Refresh() // what is shown stays
	shows("read again and failed", "Planejamento.docx")
	e.a.Invalidate()
	v.BackInFolders()
	shows("one that failed", "Não foi possível abrir esta pasta", "Tentar novamente")
	core.Folder = read
	for _, im := range []string{"D", "G"} {
		for name, id := range ids {
			if strings.HasPrefix(id, im) && a.data.core.HasFolder(id) {
				t.Errorf("%s has folders", name)
			}
		}
	}
}
