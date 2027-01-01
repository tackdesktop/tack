package teams

import (
	"encoding/json"
	"log"
	"regexp"
	"strconv"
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
	isHTML    = regexp.MustCompile(`^\s*<(?:p|div|h[1-6]|ul|ol|table|blockquote|pre)[\s>]`)
	htmlBreak = regexp.MustCompile(`<br ?/?>`)
	marks     = regexp.MustCompile("(?m)^\\s*#{1,6} |\\*\\*|__|~~|`+")
	mdAnchor  = regexp.MustCompile(`!?\[([^\]]*)\]\(([^)\s]+)[^)]*\)`)
	mdFence   = regexp.MustCompile("(?s)```.*?(?:```|$)|`[^`\n]*`")

	// what the service writes as HTML in the middle of it: who is called, a link,
	// emphasis. What the agent wrote looking like that comes escaped.
	mdCalled = regexp.MustCompile(`(?s)<(?:span|at)\b([^>]*)>(.*?)</(?:span|at)>`)
	mdLinked = regexp.MustCompile(`(?s)<a\b[^>]*href="(https?://[^"]*)"[^>]*>(.*?)</a>`)
	mdNumber = regexp.MustCompile(`\b(?:itemid|id)="(\d+)"`)
	mdMarks  = strings.NewReplacer("<strong>", "**", "</strong>", "**", "<b>", "**", "</b>", "**", "<em>", "*", "</em>", "*", "<i>", "*", "</i>", "*", "<code>", "`", "</code>", "`")
	mdTag    = regexp.MustCompile(`</?[a-zA-Z][^>]*>`)
	mdBare   = regexp.MustCompile(`(^|[\s])(https?://[^\s<>()\[\]\x02]+)`)
	mdKept   = regexp.MustCompile("\x02(\\d+)\x02")
)

// markdown is an agent's Markdown as Slack's block for it, and as plain text; who
// says who is called. The block takes what Slack's text does: <, > and & escaped.
func markdown(s string, who func(itemid int, name string) string) (text string, blocks json.RawMessage) {
	var kept []string // what is Slack's own, out of the way of the rest
	keep := func(s string) string {
		kept = append(kept, s)
		return "\x02" + strconv.Itoa(len(kept)-1) + "\x02"
	}
	s = strings.ReplaceAll(htmlBreak.ReplaceAllString(s, "\n"), "\x02", "")
	s = mdCalled.ReplaceAllStringFunc(s, func(m string) string {
		p := mdCalled.FindStringSubmatch(m)
		name := html.UnescapeString(mdTag.ReplaceAllString(p[2], ""))
		id := mdNumber.FindStringSubmatch(p[1])
		if id == nil {
			return p[2]
		}
		if n, err := strconv.Atoi(id[1]); err == nil && who != nil {
			if u := who(n, name); u != "" {
				return keep(mrkdwn([]any{obj{"type": "rich_text_section", "elements": []any{called(u)}}}))
			}
		}
		return keep("@" + escape(strings.TrimPrefix(name, "@")))
	})
	s = mdLinked.ReplaceAllString(s, "[$2]($1)")
	s = html.UnescapeString(mdTag.ReplaceAllString(mdMarks.Replace(s), ""))
	// code is as it is
	out, at := "", 0
	links := func(s string) string {
		return mdBare.ReplaceAllStringFunc(s, func(m string) string {
			p := mdBare.FindStringSubmatch(m)
			return p[1] + keep("<"+escape(p[2])+">")
		})
	}
	for _, c := range mdFence.FindAllStringIndex(s, -1) {
		out, at = out+links(s[at:c[0]])+s[c[0]:c[1]], c[1]
	}
	out += links(s[at:])
	back := func(s string) string {
		return mdKept.ReplaceAllStringFunc(s, func(m string) string {
			if n, err := strconv.Atoi(strings.Trim(m, "\x02")); err == nil && n < len(kept) {
				return kept[n]
			}
			return ""
		})
	}
	blocks, _ = json.Marshal([]any{obj{"type": "markdown", "text": back(escape(out))}})
	return back(escape(strings.TrimSpace(marks.ReplaceAllString(mdAnchor.ReplaceAllString(out, "$1"), "")))), blocks
}
