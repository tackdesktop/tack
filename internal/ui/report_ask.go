package ui

import (
	"log"

	"gioui.org/layout"

	"github.com/some-du6e/clack/internal/ui/popups"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// Reports is what Tack tells its makers, if the person lets it
// (internal/report).
type Reports interface {
	Asked() bool
	On() bool
	Set(on bool) error
	Host() string
}

// askReports asks once, after the first window has something to show.
// Closing the question without an answer asks again the next time.
func (a *App) askReports() {
	r := a.opts.Reports
	if r == nil || a.inert || a.reportsShown || r.Asked() || a.data == nil || !a.realFramed {
		return
	}
	a.reportsShown = true
	set := func(on bool) func() bool {
		return func() bool {
			if err := r.Set(on); err != nil {
				log.Printf("ui: keeping the answer about reports: %v", err)
			}
			return true
		}
	}
	yes := &popups.ModalButton{Label: quickText("Send reports", "Enviar relatórios"), Kind: popups.BtnPrimary, Do: set(true)}
	no := &popups.ModalButton{Label: quickText("Don’t send", "Não enviar"), Kind: popups.BtnOutline, Do: set(false)}
	lines := []string{
		quickText("When something breaks, "+AppName+" can tell the people who make it.", "Quando algo quebra, o "+AppName+" pode avisar quem o desenvolve."),
		quickText("What goes: the version, your system, where in "+AppName+"’s code it broke, how long it takes to open, and a random number for this installation.",
			"O que vai: a versão, o sistema, em que ponto do código quebrou, quanto o app demora para abrir e um número aleatório desta instalação."),
		quickText("What never goes: messages, names, e-mail addresses, links, files, or the name of your organization.",
			"O que nunca vai: mensagens, nomes, e-mails, links, arquivos nem o nome da sua empresa."),
		quickText("It goes to "+r.Host()+", which sees your IP address as any site does. You can change this in Preferences, Advanced.",
			"Vai para "+r.Host()+", que vê seu endereço IP, como qualquer site. Dá para mudar em Preferências, Advanced."),
	}
	a.ShowOverlay(popups.NewModal(a, popups.ModalOpts{
		Title: quickText("Help fix problems?", "Ajudar a corrigir problemas?"),
		Body: func(gtx layout.Context) layout.Dimensions {
			var rows []layout.FlexChild
			for _, l := range lines {
				rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return popups.Para(gtx, a.th, 15, 22, theme.Regular, popups.ColorsOf(a.th).Fg, l, 0)
					})
				}))
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
		},
		Buttons: []*popups.ModalButton{no, yes},
	}))
}

// reportsRow is the same answer in Preferences, Advanced.
func (p *prefsModal) reportsRow(f *prefsForm) {
	r := p.a.opts.Reports
	if r == nil {
		return
	}
	on := r.On()
	f.option("reports", quickText("Send error reports", "Enviar relatórios de erro"),
		quickText("Never messages, names or links.", "Nunca mensagens, nomes nem links."), on, false, func() {
			if err := r.Set(!on); err != nil {
				log.Printf("ui: keeping the answer about reports: %v", err)
			}
		})
}

// keepingRow lets the person have no messages stay on the computer. Turning
// it off deletes the ones there.
func (p *prefsModal) keepingRow(f *prefsForm) {
	k := p.a.opts.Keeping
	if k == nil {
		return
	}
	on := k.On()
	f.option("keeping", quickText("Keep recent messages on this computer", "Guardar mensagens recentes neste computador"),
		quickText("Encrypted, so conversations open at once, and the files of your drafts with them. Turning this off deletes them.", "Criptografadas, para as conversas abrirem na hora, e com elas os arquivos dos seus rascunhos. Desligar apaga tudo."), on, false, func() {
			go func() { // what drafts have may be much to read
				if err := k.Set(!on); err != nil {
					log.Printf("ui: keeping recent messages: %v", err)
				}
				p.a.Invalidate()
			}()
		})
}
