package ui

import (
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/aloud"
)

// With a screen reader at work, what is on screen has its words: a button what it
// does, a message who wrote it and when, a field what is in it. What a dialog
// covers isn't there, and a click on the item does what it says.
func TestTackReadAloud(t *testing.T) {
	said := make(chan string, 16)
	aloud.Voice = func(s string) { said <- s }
	defer func() { aloud.Voice = nil }()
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
		"Mensagem", "Negrito", "Anexar", "Adicionar emoji"} {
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
	if got := how("7 membros"); got.Kind != aloud.Button {
		t.Errorf("who is in the channel: %+v", got)
	}
	// a link in a message is a button of its own, and the message is still read whole
	link := how("contoso.example/guia")
	if said := how("Elisa Rascunho, "); link.Kind != aloud.Button || link.In != said.ID || !strings.Contains(said.Name, "Subi a nova versão do guia de componentes: contoso.example/guia") {
		t.Errorf("the link is %+v, in %+v", link, said)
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

	send := func() (it aloud.Item) {
		all = read()
		if i := slices.IndexFunc(all, func(it aloud.Item) bool { return it.Name == i18n.L("Send now") }); i >= 0 {
			it = all[i]
		}
		return it
	}
	if it := send(); !it.Off || it.Kind != aloud.Button {
		t.Errorf("with nothing written, the button that sends is %+v", it)
	}

	// the keys: the message they are on, a suggestion, a choice of a menu
	reached := func() string {
		all = read()
		for _, it := range all {
			if it.Focused && it.Kind != aloud.Field {
				return it.Name
			}
		}
		return ""
	}
	if got := reached(); got != "" {
		t.Errorf("the keys are in the message field, and on %q", got)
	}
	e.a.kbRelated = kbRelNav // as up from the message field
	e.a.focusList(e.a.convos[ids["engenharia-geral"]+"/"])
	e.settle(300 * time.Millisecond)
	if got := reached(); !strings.HasPrefix(got, "Bruno Amostra, ") || !strings.Contains(got, "chegou agora") {
		t.Errorf("out of the message field, the keys are on %q", got)
	}
	e.press(key.NameUpArrow, 0)
	if got := reached(); !strings.Contains(got, "consegue olhar o PR") {
		t.Errorf("up, the keys are on %q", got)
	}
	e.a.convos[ids["engenharia-geral"]+"/"].comp.Focus()
	e.settle(300 * time.Millisecond)
	e.typeText("@an")
	e.settle(300 * time.Millisecond)
	if got := reached(); got != "" {
		t.Errorf("still writing, the keys are on %q", got)
	}
	if !slices.ContainsFunc(all, func(it aloud.Item) bool { return it.Name == "Ana Modelo, Enter" }) {
		t.Errorf("the suggestion isn't read by its name: %+v", all)
	}
	e.press(key.NameDownArrow, 0)
	if got := reached(); !strings.HasPrefix(got, "Ana Modelo") {
		t.Errorf("the suggestion is %q", got)
	}
	e.press(key.NameEscape, 0)
	for range 3 {
		e.press(key.NameDeleteBackward, 0)
	}

	// and the sidebar, a menu, the search
	e.a.sidebar.kb.wantFocus = "first"
	e.settle(300 * time.Millisecond)
	first := reached()
	e.press(key.NameDownArrow, 0)
	if second := reached(); first == "" || second == "" || first == second {
		t.Errorf("in the sidebar the keys went from %q to %q", first, second)
	}
	e.a.convos[ids["engenharia-geral"]+"/"].comp.Focus()
	e.settle(300 * time.Millisecond)
	if got := reached(); got != "" {
		t.Errorf("back in the message field, the keys are on %q", got)
	}
	e.press("K", key.ModShortcut)
	e.settle(time.Second)
	e.press(key.NameDownArrow, 0)
	if got := reached(); got == "" {
		t.Errorf("no result of the search is where the keys are: %+v", all)
	}
	if i := slices.IndexFunc(all, func(it aloud.Item) bool { return it.Kind == aloud.Field }); i < 0 || !strings.HasPrefix(all[i].Name, "Busque ") {
		t.Errorf("the search field isn't called what it is: %+v", all)
	}
	e.press(key.NameEscape, 0)
	e.press(key.NameEscape, 0)
	e.a.convos[ids["engenharia-geral"]+"/"].comp.Focus()
	e.settle(300 * time.Millisecond)

	e.typeText("quase lá")
	if it := send(); it.Off || it.Kind != aloud.Button {
		t.Errorf("with something written, the button that sends is %+v", it)
	}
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
