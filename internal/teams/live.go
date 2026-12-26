package teams

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/slack"
)

// Live makes the made-up tenant act: a few messages come in on their own,
// and people answer the viewer. It stands in for Teams' realtime socket.
func (b *Bridge) Live(ctx context.Context) {
	b.reply = func(ch string, m slack.Message) { b.answer(ctx, ch, m) }
	go func() {
		script := []struct {
			after              time.Duration
			conv, from, thread string // names; thread is a word of the root
			content            string
		}{
			{15 * time.Second, "deploys", "Diego Fictício", "", `<p>Começando o deploy da <strong>v2.14.2</strong></p>`},
			{20 * time.Second, "deploys", "Diego Fictício", "Começando", `<p>Terminou, tudo verde ✅</p>`},
			{25 * time.Second, "App da loja", "Elisa Rascunho", "", `<p>Mandei a versão final dos ícones 🎨</p>`},
		}
		for _, s := range script {
			if !wait(ctx, s.after-3*time.Second) {
				return
			}
			ch, from := b.convNamed(s.conv), b.userNamed(s.from)
			root := b.find(ch, s.thread)
			if !b.typing(ctx, ch, from, root, 3*time.Second) {
				return
			}
			b.receive(ch, from, root, s.content, nil)
		}
	}()
}

func wait(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

func (b *Bridge) typing(ctx context.Context, ch, user, thread string, d time.Duration) bool {
	b.sess.World.ReceiveTyping(user, ch, thread)
	return wait(ctx, d)
}

// receive is a Teams NewMessage event: the same translation history uses.
func (b *Bridge) receive(ch, user, root, content string, ms []Mention) string {
	raw, _ := json.Marshal(ms)
	tm := Message{ID: "1", From: b.mriOfUser(user), MessageType: "RichText/Html", Content: content, Properties: Properties{Mentions: string(raw)}}
	m, ok, err := b.message(tm)
	if err != nil || !ok {
		return ""
	}
	m.TS, m.ThreadTS = "", root
	return b.sess.World.Receive(ch, m)
}

func (b *Bridge) convNamed(name string) string {
	for _, c := range b.sess.WS.Convs {
		if c.Name == name {
			return c.ID
		}
	}
	return ""
}

func (b *Bridge) userNamed(name string) string {
	for id, u := range b.users {
		if u.Name == name {
			return id
		}
	}
	return ""
}

// find is the newest post in ch with word in it.
func (b *Bridge) find(ch, word string) string {
	if word == "" {
		return ""
	}
	return b.sess.World.FindPost(ch, word)
}

func (b *Bridge) answer(ctx context.Context, ch string, m slack.Message) {
	var others []string
	for _, id := range b.members[ch] {
		if id != demo.SelfID {
			others = append(others, id)
		}
	}
	if len(others) == 0 {
		return
	}
	from, mentioned := others[0], false
	for _, id := range others {
		if strings.Contains(m.Text, "<@"+id+">") {
			from, mentioned = id, true
			break
		}
	}
	root := m.ThreadTS
	if len(others) > 1 && !mentioned && root == "" { // a post nobody was called in: a reaction is enough
		if wait(ctx, 2*time.Second) {
			b.sess.World.ReceiveReaction(from, ch, m.TS, "+1", true)
		}
		return
	}
	if strings.HasPrefix(ch, "C") && root == "" {
		root = m.TS // a channel answers in the thread
	}
	if !wait(ctx, time.Second) || !b.typing(ctx, ch, from, root, 2*time.Second) {
		return
	}
	if strings.HasPrefix(ch, "D") && strings.Contains(strings.ToLower(m.Text), "liga") {
		b.card(ch, `📞 <b>`+b.nameOf(from)+`</b> está ligando. <a href="`+b.callURL(ch)+`">Atender no Teams web</a>`)
		return
	}
	b.receive(ch, from, root, `<p>Recebi aqui no "Teams" 👌</p>`, nil)
}

func (b *Bridge) mriOfUser(id string) string {
	u, _ := b.person(id)
	return u.MRI
}
