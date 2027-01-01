package messages

import (
	"strings"
	"testing"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// Every line Slack writes of who came, who left and what changed is in the
// person's language, and the names in it are as they are.
func TestSystemTextTranslated(t *testing.T) {
	app, _, _ := shotsApp(t)
	h := coreHost{app: app, th: theme.New(false)}
	i18n.SetLocale("pt-BR", nil)
	t.Cleanup(func() { i18n.SetLocale(i18n.EnUS, nil) })
	app.S.PutConv(slack.Conversation{ID: "G1", IsMPIM: true, Name: "mpdm-a--b-1"})
	const channel, group = tShots, "G1"
	for _, c := range []struct {
		m    core.Message
		want string
	}{
		{core.Message{Channel: group, Subtype: "channel_join", Inviter: "U2"}, " entrou na conversa, por convite de "},
		{core.Message{Channel: group, Subtype: "channel_leave"}, " saiu da conversa"},
		{core.Message{Channel: group, Subtype: "channel_name", NewName: "Home"}, " deu à conversa o nome “Home”."},
		{core.Message{Channel: channel, Subtype: "channel_name", OldName: "Home", NewName: "Copy"}, " renomeou o canal de “Home” para “Copy”."},
		{core.Message{Channel: channel, Subtype: "channel_purpose", Purpose: "Home"}, " definiu a descrição do canal: Home"},
		{core.Message{Channel: channel, Subtype: "channel_purpose"}, " apagou a descrição do canal"},
		{core.Message{Channel: channel, Subtype: "channel_topic", Topic: "Home"}, " definiu o tópico do canal: Home"},
	} {
		c.m.User = "U1"
		spans, _, ok := systemText(h, app, &c.m, true)
		var got strings.Builder
		for _, s := range spans {
			if s.Kind != richtext.User {
				got.WriteString(s.Text)
			}
		}
		if !ok || got.String() != c.want {
			t.Errorf("%s: %q, not %q", c.m.Subtype, got.String(), c.want)
		}
	}
}
