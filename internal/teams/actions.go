package teams

import (
	"encoding/json"
	"errors"
	"log"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/slack"
)

// What Teams has and Slack doesn't, where Slack puts what apps add: message
// shortcuts and slash commands.

const actSeen = "tack_seen"

func (b *Bridge) shortcuts() []demo.Shortcut {
	list := []demo.Shortcut{{ID: actSeen, Name: say("Seen by", "Visto por"), Text: say("Who has read this message", "Quem já leu esta mensagem"), OnMessage: true},
		{ID: actTranslate, Name: say("Translate", "Traduzir"), Text: say("This message in your language", "Esta mensagem no seu idioma"), OnMessage: true}}
	if b.agentHere.Load() {
		list = append(list, demo.Shortcut{ID: actRecap, Name: say("Summarize with Claude", "Resumir com o Claude"), Text: say("The thread, or everything since this message", "A thread, ou tudo a partir desta mensagem"), OnMessage: true})
	}
	return list
}

func (b *Bridge) commands() []demo.Command {
	usage := say("[message]", "[mensagem]")
	list := []demo.Command{
		{Name: "/important", Text: say("Send a message marked as important", "Enviar uma mensagem marcada como importante"), Usage: usage},
		{Name: "/urgent", Text: say("Send a message marked as urgent: Teams reminds them for 20 minutes", "Enviar uma mensagem urgente: o Teams avisa a pessoa por 20 minutos"), Usage: usage},
		{Name: gifCommand, Text: say("Find a GIF and see it before you send it", "Achar um GIF e ver antes de enviar"), Usage: say("[words]", "[palavras]")},
	}
	if b.agentHere.Load() {
		list = append(list, demo.Command{Name: recapCommand, Text: say("Claude summarizes what you haven’t read here, or answers about it", "O Claude resume o que você não leu aqui, ou responde sobre isso"), Usage: say("[question]", "[pergunta]")})
	}
	return list
}

// actionsChanged has the client ask for the shortcuts and commands again.
func (b *Bridge) actionsChanged() {
	b.sess.World.Push(map[string]any{"type": "app_actions_updated"})
}

// shortcut runs one of them on a message.
func (b *Bridge) shortcut(id, ch, ts string) error {
	if id == actRecap && b.agentHere.Load() {
		go b.recap(ch, ts, "")
		return nil
	}
	run := map[string]func(ch, ts string) (string, error){actSeen: b.seenBy, actTranslate: b.translated}[id]
	if run == nil {
		return errNotHere
	}
	text, err := run(ch, ts)
	if err != nil {
		return logged(err)
	}
	b.whisper(ch, ts, text)
	return nil
}

// command runs a slash command.
func (b *Bridge) command(name string, ch string, m slack.Message) error {
	if _, ok := b.convOf(ch); name == gifCommand && ok && ch != agentConv && ch != calConv && ch != callsConv {
		return b.giphy(ch, m)
	}
	if _, ok := b.convOf(ch); name == recapCommand && ok && b.agentHere.Load() && ch != agentConv {
		go b.recap(ch, m.ThreadTS, strings.TrimSpace(plainText(m.Text)))
		return nil
	}
	level := map[string]string{"/important": "high", "/urgent": "urgent"}[name]
	conv, ok := b.convOf(ch)
	if level == "" || !ok || ch == agentConv || ch == calConv {
		return errNotHere
	}
	if level == "urgent" && strings.HasPrefix(ch, "C") {
		return errors.New("teams: urgente só existe em conversas") // Teams has it in chats only
	}
	if strings.TrimSpace(m.Text) == "" && len(m.Blocks) == 0 {
		return errors.New("teams: sem texto")
	}
	key, try, _ := b.tryOf(name, ch, m.ThreadTS, m.Text, string(m.Blocks))
	m.ClientMsgID = try
	_, err := b.send(ch, m, level)
	b.mu.Lock()
	_, doubt := b.doubt[try]
	b.mu.Unlock()
	if !doubt {
		try = ""
	}
	b.keepTry(key, try)
	if err != nil {
		return err
	}
	go func() { // it shows as it arrived
		if err := b.refresh(b.ctx, conv); err != nil {
			log.Printf("teams: %v", err)
		}
	}()
	return nil
}

// importanceOf is a message's importance as it shows here.
func importanceOf(m rawMessage) (slack.Attachment, bool) {
	level := ""
	_ = json.Unmarshal(m.Properties["importance"], &level)
	switch strings.ToLower(level) {
	case "high":
		return slack.Attachment{Color: "c4314b", Text: ":exclamation: *" + say("Important", "Importante") + "*", Fallback: say("Important", "Importante"), MrkdwnIn: []string{"text"}}, true
	case "urgent":
		return slack.Attachment{Color: "c4314b", Text: ":rotating_light: *" + say("Urgent", "Urgente") + "*", Fallback: say("Urgent", "Urgente"), MrkdwnIn: []string{"text"}}, true
	}
	return slack.Attachment{}, false
}

const seenNames = 30

// seenBy says who read a message, as far as Teams tells: not in channels, nor
// in chats of an organization that turned receipts off.
func (b *Bridge) seenBy(ch, ts string) (string, error) {
	conv, ok := b.convOf(ch)
	m, here := b.sess.World.Message(ch, ts)
	if !ok || !here {
		return "", errNotHere
	}
	unknown := say("Teams doesn’t tell who read messages in this conversation.", "O Teams não informa quem leu as mensagens desta conversa.")
	if strings.HasPrefix(ch, "C") || !strings.HasPrefix(conv, "19:") {
		return unknown, nil
	}
	ctx, cancel := b.writing()
	defer cancel()
	var res struct {
		Horizons []struct {
			ID      string `json:"id"`
			Horizon string `json:"consumptionhorizon"`
		} `json:"consumptionhorizons"`
	}
	err := b.remote.do(ctx, "quem leu", "GET", audIC3, b.remote.chat+"/v1/threads/"+url.PathEscape(conv)+"/consumptionhorizons", nil, &res)
	if isStatus(err, 403) || isStatus(err, 404) {
		return unknown, nil
	}
	if err != nil {
		return "", err
	}
	at, _ := strconv.ParseInt(teamsID(ts), 10, 64)
	var read, not []string
	var mris []string
	for _, h := range res.Horizons {
		mris = append(mris, h.ID)
	}
	b.introduce(mris)
	for _, h := range res.Horizons {
		id := b.userID(h.ID)
		if h.ID == b.tenant.Self || id == m.User || !strings.HasPrefix(h.ID, "8:") {
			continue
		}
		until, _, _ := strings.Cut(h.Horizon, ";")
		n, _ := strconv.ParseInt(strings.TrimSpace(until), 10, 64)
		if n >= at {
			read = append(read, "<@"+id+">")
		} else {
			not = append(not, "<@"+id+">")
		}
	}
	if len(read)+len(not) == 0 {
		return unknown, nil
	}
	return seenText(read, not), nil
}

func seenText(read, not []string) string {
	list := func(ids []string) string {
		slices.Sort(ids)
		more := len(ids) - seenNames
		if more <= 0 {
			return strings.Join(ids, ", ")
		}
		return strings.Join(ids[:seenNames], ", ") + say(" and ", " e mais ") + strconv.Itoa(more) + say(" more", "")
	}
	if len(read) == 0 {
		return ":eyes: " + say("Nobody has read it yet.", "Ninguém leu ainda.")
	}
	out := ":eyes: *" + say("Seen by", "Visto por") + ":* " + list(read)
	if len(not) > 0 {
		out += "\n" + say("Not yet: ", "Ainda não: ") + list(not)
	}
	return out
}
