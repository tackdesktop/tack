package ui

import (
	"context"
	"encoding/json"
	"image"
	"os"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/ui/popups"
)

// The composer's lists open for each of their characters, one after another.
func TestTackAutocomplete(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1440, 900), 1)
	ch := ids["engenharia-geral"]
	e.openChannel(ch)
	e.until(ch, 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	e.settle(300 * time.Millisecond)
	e.click(image.Pt(900, 810))
	e.settle(200 * time.Millisecond)
	comp := e.a.convoFor(ch, "").comp.(composerBox).Composer
	for _, s := range []string{"@", "/", "#", ":smi", ":rir", ":coração", "/", "@b"} {
		e.typeText(s)
		e.settle(600 * time.Millisecond)
		if !comp.PopupOpen() {
			t.Errorf("%q opened no list (the text is %q)", s, comp.DocText())
		}
		for range []rune(s) {
			e.key(key.NameDeleteBackward, 0)
		}
		e.settle(100 * time.Millisecond)
	}
}

// Slack's own commands run in the app where there is no Slack to run them.
func TestTackCommands(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1200, 800), 1)
	c, ch, ctx := e.a.data.core, ids["engenharia-geral"], context.Background()
	all, err := c.Commands(ctx, "")
	if err != nil || len(all) < 20 {
		t.Fatalf("%d commands, %v", len(all), err)
	}
	for _, k := range all {
		if k.Type == "core" && (k.Desc == "" || strings.Contains(k.Desc, " the ") || strings.Contains(k.Desc, " your ")) {
			t.Errorf("%s: %q", k.Name, k.Desc)
		}
	}
	run := func(cmd, text string, params ...core.CommandParam) string {
		t.Helper()
		o := core.CommandOpts{Channel: ch, Command: cmd, Text: text, Params: params}
		if text != "" {
			o.Blocks, _ = json.Marshal([]any{map[string]any{"type": "rich_text", "elements": []any{map[string]any{"type": "rich_text_section",
				"elements": []any{map[string]any{"type": "text", "text": text}}}}}})
		}
		r, err := c.Command(ctx, o)
		if err != nil {
			return "erro: " + core.CommandFailureText(err, cmd)
		}
		return r.Response
	}
	for _, k := range []struct{ cmd, text, want string }{
		{"/away", "", "ausente"}, {"/away", "", "ativo"}, {"/away", "", "ausente"}, {"/active", "", "ativo"},
		{"/dnd", "2 horas", "pausadas até"}, {"/dnd", "", "voltaram"}, {"/dnd", "amanhã", "amanhã às 9h"}, {"/dnd", "fim", "voltaram"}, {"/dnd", "sei lá", "erro: Não entendi"},
		{"/status", ":palm_tree: De férias", "De férias"}, {"/status", "limpar", "limpo"},
		{"/mute", "#canal-que-nao-existe", "erro: Não"},
		{"/mute", "", "está sem som"}, {"/mute", "", "voltou a avisar"},
		{"/who", "", "pessoas aqui"}, {"/me", "", "erro: Digite o que"}, {"/invite", "", "erro"}, {"/remind", "x", "erro: Digite só"},
	} {
		if got := run(k.cmd, k.text); !strings.Contains(got, k.want) {
			t.Errorf("%s %s: %q, want %q", k.cmd, k.text, got, k.want)
		}
	}
	for cmd, want := range map[string]string{"/shrug": `quem sabe ¯\_(ツ)_/¯`, "/me": "quem sabe"} {
		if got := run(cmd, "quem sabe"); got != "" {
			t.Errorf("%s: %q", cmd, got)
		}
		e.until(cmd, 10*time.Second, func() bool {
			ms := c.S.Timeline(ch).Msgs
			last := string(ms[len(ms)-1].Blocks)
			return strings.Contains(richtext.PlainText(c.MessageFromSlack(ch, &ms[len(ms)-1]).Doc), want) && (cmd != "/me" || strings.Contains(last, `"italic":true`))
		})
	}
}

// What a command would change of what the person didn't name, or for longer
// than they think, it asks about first.
func TestTackCommandsAsk(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1200, 800), 1)
	c, ch, ctx := e.a.data.core, ids["engenharia-geral"], context.Background()
	muted := func() bool { c.S.RLock(); defer c.S.RUnlock(); return c.S.Muted[ch] }
	somebody := ""
	for _, u := range c.KnownUsers() {
		if u.ID != c.Self().ID && !u.IsBot {
			somebody = u.ID
		}
	}
	who := []core.CommandParam{{Type: "mention", Value: somebody}}
	if _, err := c.Command(ctx, core.CommandOpts{Channel: ch, Command: "/mute", Text: "@x", Params: who}); err == nil || muted() {
		t.Errorf("/mute somebody: %v, and here is muted: %v", err, muted())
	}

	in := func(team string, may bool) (*core.InviteModalRequest, error) {
		c.TeamOf = func(string) (string, bool, bool) { return team, true, may }
		r, err := c.Command(ctx, core.CommandOpts{Channel: ch, Command: "/invite", Text: "@x", Params: who})
		return r.Invite, err
	}
	if r, err := in("Engenharia", true); err != nil || r == nil || r.AddPeople != ch || len(r.AddUsers) != 1 || r.AddUsers[0] != somebody {
		t.Errorf("/invite to a team's channel doesn't ask: %+v %v", r, err)
	}
	if r, err := in("Engenharia", false); err == nil || r != nil {
		t.Errorf("/invite without the right to: %+v %v", r, err)
	}

	status := func(text string) string {
		r, err := c.Command(ctx, core.CommandOpts{Channel: ch, Command: "/status", Text: text})
		if err != nil {
			t.Fatal(err)
		}
		return r.Response
	}
	status("Em viagem")
	e.until("the status shows", 5*time.Second, func() bool { return strings.Contains(status(""), "Em viagem") })
	status("limpar")
	e.until("no status", 5*time.Second, func() bool { return strings.Contains(status(""), "sem status") })
}

// Return right after a name calls who it names, not who was picked before it.
func TestHuddlePickerReturn(t *testing.T) {
	e, _, _ := tackWindow(t, "pt-BR", image.Pt(1200, 800), 1)
	got := ""
	m := popups.NewHuddleStartModal(e.a, []popups.SectionConv{{ID: "D1", Name: "Ana Modelo", DM: true}, {ID: "D2", Name: "Bruno Amostra", DM: true}}, func(ch string) { got = ch })
	e.a.ShowOverlay(m)
	e.settle(300 * time.Millisecond)
	m.Pick("D1")
	e.frame()
	e.r.Queue(key.EditEvent{Text: "bruno"}, key.SelectionEvent{Start: 5, End: 5}, key.Event{Name: key.NameReturn, State: key.Press}, key.Event{Name: key.NameReturn, State: key.Release})
	e.settle(200 * time.Millisecond)
	if got != "D2" {
		t.Errorf("it called %q", got)
	}
}

// What the app says to the viewer alone is said by the app, with its name and
// its picture, and it isn't somebody to write to.
func TestTackSpeaksForItself(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1200, 800), 1)
	c, ch := e.a.data.core, ids["engenharia-geral"]
	e.openChannel(ch)
	e.settle(500 * time.Millisecond)
	ts := c.CommandFeedback(ch, "", "Seu status é ativo.")
	e.settle(500 * time.Millisecond)
	m, ok := c.S.Find(ch, ts)
	if !ok {
		t.Fatal("it wasn't said")
	}
	u, ok := c.User(m.User)
	if !ok || u.Name != AppName || u.Avatar == "" {
		t.Errorf("it is said by %+v (%v)", u, ok)
	}
	for _, p := range c.KnownUsers() {
		if p.ID == m.User {
			t.Error("it is one of the people")
		}
	}
	if dir := os.Getenv("TACK_RESIZER_SHOTS"); dir != "" {
		e.shotTo(t, dir, "speaks")
	}
}
