package ui

import (
	"context"
	"encoding/json"
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/richtext"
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
		{"/away", "", "ausente"}, {"/away", "", "disponível"}, {"/away", "", "ausente"}, {"/active", "", "disponível"},
		{"/dnd", "2 horas", "pausadas até"}, {"/dnd", "", "voltaram"}, {"/dnd", "amanhã", "amanhã às 9h"}, {"/dnd", "fim", "voltaram"}, {"/dnd", "sei lá", "erro: Não entendi"},
		{"/status", ":palm_tree: De férias", "De férias"}, {"/status", "limpar", "limpo"},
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
