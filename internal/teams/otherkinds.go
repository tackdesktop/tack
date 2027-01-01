package teams

import (
	"encoding/json"
	"log"
	"regexp"
	"strings"

	"golang.org/x/net/html"

	"github.com/some-du6e/clack/internal/slack"
)

// markdownKind is what some agents write: Markdown, unless the service made it
// HTML already.
const markdownKind = "RichText/ExtendedMarkdown"

// unseen are the kinds of message that Teams itself shows nowhere in a
// conversation: what a call left in its history, a room it suggests.
var unseen = regexp.MustCompile(`^RichText/(CallLog.*|Media_CallLog.*|Media_LocalRecording|Media_MeetingObjects|RoomSuggestion)$`)

// otherKind says what is in a message of a kind that isn't text nor media: one
// from a phone, from Skype, or newer than Tack. Nobody is left without knowing
// that it came.
func otherKind(m rawMessage) (content string, open slack.Attachment) {
	root, err := html.Parse(strings.NewReader(m.Content))
	if err != nil {
		root = &html.Node{}
	}
	named := func(tag, name string) (out []string) {
		for n := range root.Descendants() {
			if n.Type != html.ElementNode || n.Data != tag {
				continue
			}
			s := ""
			if name != "" {
				s = attr(n, name)
			} else if n.FirstChild != nil && n.FirstChild.Type == html.TextNode {
				s = n.FirstChild.Data
			}
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, html.EscapeString(clip(s, 200)))
			}
		}
		return out
	}
	about := func(what string, names []string) (string, slack.Attachment) {
		if len(names) > 0 {
			what += ": " + strings.Join(names[:min(len(names), 10)], ", ")
		}
		return openInstead(m, what)
	}
	switch m.MessageType {
	case "RichText/Sms":
		return m.Content, open
	case "RichText/Location":
		what := "📍 " + say("Location", "Localização")
		for n := range root.Descendants() {
			if n.Type == html.ElementNode && n.Data == "a" && safeURL(attr(n, "href")) {
				where := strings.TrimSpace(plain(n))
				if where == "" {
					where = attr(n, "href")
				}
				return "<p>" + what + `: <a href="` + html.EscapeString(attr(n, "href")) + `">` + html.EscapeString(where) + "</a></p>", open
			}
		}
		return about(what, named("location", "address"))
	case "RichText/Contacts":
		return about("👤 "+say("Contact", "Contato"), named("c", "f"))
	case "RichText/Files":
		return about("📎 "+say("File", "Arquivo"), named("file", ""))
	}
	if _, told := mediaTold.LoadOrStore(m.MessageType, true); !told {
		log.Printf("teams: %s is made of %s", m.MessageType, skeleton(m.Content))
	}
	return openInstead(m, say("A message that only Teams can show", "Mensagem que só o Teams mostra"))
}

var (
	isHTML    = regexp.MustCompile(`^\s*<(?:p|div|h[1-6]|ul|ol|table|blockquote|pre|span)[\s>]`)
	htmlBreak = regexp.MustCompile(`<br ?/?>`)
	marks     = regexp.MustCompile("(?m)^\\s*#{1,6} |\\*\\*|__|~~|`+")
	mdAnchor  = regexp.MustCompile(`!?\[([^\]]*)\]\(([^)\s]+)[^)]*\)`)
)

// markdown is an agent's Markdown as Slack's block for it, and as plain text.
func markdown(s string) (text string, blocks json.RawMessage) {
	s = html.UnescapeString(spans.ReplaceAllString(htmlBreak.ReplaceAllString(s, "\n"), ""))
	blocks, _ = json.Marshal([]any{obj{"type": "markdown", "text": s}})
	return escape(strings.TrimSpace(marks.ReplaceAllString(mdAnchor.ReplaceAllString(s, "$1"), ""))), blocks
}
