package teams

import (
	"encoding/json"
	"log"
	"strings"
	"sync"

	"golang.org/x/net/html"

	"github.com/some-du6e/clack/internal/slack"
)

// Media Teams has a kind of message for and Tack doesn't show: a voice message
// from the phone, a video. It says what it is, and opens in Teams.
func otherMedia(m rawMessage) (content string, open slack.Attachment) {
	what := say("Media", "Mídia")
	switch kind := strings.ToLower(strings.TrimPrefix(m.MessageType, "RichText/Media_")); {
	case strings.Contains(kind, "audio"):
		what = say("🎤 Voice message", "🎤 Mensagem de voz")
	case strings.Contains(kind, "video"):
		what = say("🎬 Video", "🎬 Vídeo")
	case strings.Contains(kind, "file"):
		what = say("📎 File", "📎 Arquivo")
	}
	if _, told := mediaTold.LoadOrStore(m.MessageType, true); !told {
		log.Printf("teams: %s is made of %s", m.MessageType, skeleton(m.Content))
	}
	return openInstead(m, what)
}

// openInstead says what is in m, and opens it where it can be seen.
func openInstead(m rawMessage, what string) (content string, open slack.Attachment) {
	label := say("Open in Teams", "Abrir no Teams")
	raw, _ := json.Marshal([]any{obj{"type": "actions", "block_id": "o" + m.ID, "elements": []any{
		obj{"type": "button", "action_id": openCard, "value": m.ID, "text": obj{"type": "plain_text", "text": label}}}}})
	return "<p>" + what + "</p>", slack.Attachment{Blocks: raw, Fallback: label}
}

var mediaTold sync.Map // message type -> true, once its shape is in the log

// skeleton is the elements of content and their attributes' names: how such a
// message is made, and nothing of what it says.
func skeleton(content string) string {
	var out []string
	z := html.NewTokenizer(strings.NewReader(content))
	for len(out) < 20 {
		t := z.Next()
		if t == html.ErrorToken {
			break
		}
		if t != html.StartTagToken && t != html.SelfClosingTagToken {
			continue
		}
		tok := z.Token()
		s := tok.Data
		for _, a := range tok.Attr {
			s += " " + a.Key
		}
		out = append(out, "<"+clip(s, 120)+">")
	}
	return strings.Join(out, "")
}
