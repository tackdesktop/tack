package ui

import (
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/app"

	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/aloud"
)

// With a screen reader at work, what is on screen has its words: a button what it
// does, a message who wrote it and when, a field what is in it. What a dialog
// covers isn't there, and a click on the item does what it says.
func TestTackReadAloud(t *testing.T) {
	said := make(chan string, 16)
	announce = func(s string) { said <- s }
	defer func() { announce = app.Announce }()
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(1440, 900), 1)
	e.a.focused = true
	e.openChannel(ids["engenharia-geral"])
	read := func() []aloud.Item {
		e.settle(time.Second)
		e.drawnFrame()
		return aloud.Read(&e.r, image.Pt(1440, 900))
	}
	if all := read(); len(slices.DeleteFunc(all, func(i aloud.Item) bool { return i.Kind == aloud.Field })) > 0 {
		t.Fatal("words are kept with nobody to read them")
	}
	aloud.Set(true)
	defer aloud.Set(false)
	all := read()
	find := func(name string) int {
		return slices.IndexFunc(all, func(i aloud.Item) bool { return strings.HasPrefix(i.Name, name) })
	}
	last := -1
	for _, name := range []string{"Histórico", "Buscar em Contoso", "Ajuda", "DMs, 2", "Criar novo", "Alex Exemplo", "Nova mensagem",
		"Threads, 1", "engenharia-geral", "Mover canal", "Buscar no canal", "Ana Modelo, ", "polegar para cima, 3", "Elisa Rascunho, ", "Bruno Amostra, ",
		"Mensagem", "Negrito", "Anexar", "Emoji"} {
		i := last + 1 + slices.IndexFunc(all[last+1:], func(i aloud.Item) bool { return strings.HasPrefix(i.Name, name) })
		if i == last {
			t.Fatalf("%q isn't there, or is before what it follows", name)
		}
		last = i
	}
	message := func() int {
		return slices.IndexFunc(all, func(i aloud.Item) bool {
			return i.Kind == aloud.Text && strings.HasPrefix(i.Name, "Ana Modelo, ") && strings.Contains(i.Name, "me avisa por aqui.") && strings.Contains(i.Name, "3 respostas")
		})
	}
	if message() < 0 {
		t.Fatalf("the message isn't read as one: %+v", all)
	}

	how := func(name string) aloud.Item {
		t.Helper()
		i := find(name)
		if i < 0 {
			t.Fatalf("%q isn't there", name)
		}
		return all[i]
	}
	tab := slices.IndexFunc(all, func(i aloud.Item) bool { return i.Name == "Mensagens" })
	if tab < 0 || !all[tab].Selected || !how("engenharia-geral").Selected || how("DMs, 2").Selected || !how("Início").Selected {
		t.Error("what is open isn't told from the rest")
	}
	if got := how("vendas-geral").Name; got != "vendas-geral, Não lida" {
		t.Errorf("a conversation with something new reads %q", got)
	}

	// what comes to the conversation is said, and what is for a moment on screen
	hears := func(want string) {
		t.Helper()
		e.until(want, 10*time.Second, func() bool {
			e.frame()
			select {
			case got := <-said:
				if got != want {
					t.Fatalf("said %q, want %q", got, want)
				}
				return true
			default:
				return false
			}
		})
	}
	var bruno string
	for _, id := range e.a.data.core.S.ConvIDs() {
		if c, ok := e.a.data.core.S.Conv(id); ok && c.IsIM {
			if u, ok := e.a.data.core.User(c.User); ok && u.Name == "Bruno Amostra" {
				bruno = c.User
			}
		}
	}
	comes := func(ch, text string) {
		_, ev := s.FS.PostQuiet(ids[ch], bruno, text)
		s.FS.Push(ev)
	}
	comes("deploys", "isto é em outra conversa")
	comes("engenharia-geral", "chegou agora")
	hears("Bruno Amostra: chegou agora")
	e.a.Toast("Link copied")
	hears(i18n.L("Link copied"))

	e.typeText("quase lá")
	all = read()
	i := slices.IndexFunc(all, func(i aloud.Item) bool { return i.Focused })
	if i < 0 || all[i].Value != "quase lá" || !strings.Contains(all[i].Name, "engenharia-geral") {
		t.Fatalf("the field being typed in reads %+v", all)
	}

	at := all[find("Preferências")].At
	e.clickAt(at.Min.Add(at.Max).Div(2), 0)
	all = read()
	if find("Disponibilidade") < 0 || find("Fechar") < 0 {
		t.Fatal("the dialog isn't read")
	}
	if find("Threads") >= 0 || message() >= 0 {
		t.Fatal("what the dialog covers is read")
	}
	if !how("Notificações").Selected || how("Fechar").Selected {
		t.Error("the page of the dialog that is open isn't told")
	}
	box := how("Novos huddles")
	if box.Kind != aloud.Check {
		t.Fatalf("a box reads %+v", box)
	}
	e.clickAt(box.At.Min.Add(box.At.Max).Div(2), 0)
	all = read()
	if got := how("Novos huddles"); got.On == box.On {
		t.Errorf("ticked, it reads %+v", got)
	}
}
