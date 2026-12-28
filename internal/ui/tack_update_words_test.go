package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/i18n"
)

// The phrases that name the app are whole in Portuguese too: put together
// from pieces they stayed in English, in the dialog that asks to restart.
func TestUpdateWordsInPortuguese(t *testing.T) {
	name := AppName
	SetAppName("Tack")
	t.Cleanup(func() { SetAppName(name) })
	i18n.SetLocale("pt-BR", nil)
	t.Cleanup(func() { i18n.SetLocale(i18n.EnUS, nil) })
	now := time.Now()
	for got, want := range map[string]string{
		updRowRestart():                                      "Reiniciar o Tack",
		updRowFailed():                                       "Não foi possível atualizar o Tack",
		agoText(now.Add(-5*time.Minute), now):                "há 5 minutos",
		updatePendingText("v9.0.0"):                          "O Tack v9.0.0 ainda está sendo publicado. Tente de novo em um minuto.",
		nsApp.T("Quit {app}", "app", AppName):                "Sair do Tack",
		nsApp.T("Restart and update {app}?", "app", AppName): "Reiniciar e atualizar o Tack?",
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	if s := updDialogText() + updHuddleAlert(); strings.Contains(s, "restart") || !strings.Contains(s, "o Tack fica atualizado") {
		t.Errorf("the dialog says %q", s)
	}
}
