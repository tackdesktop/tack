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
	mdFence   = regexp.MustCompile("(?s)```.*?(?:```|$)|``[^\n]+?``|`[^`\n]*`")

	// what the service writes as HTML in the middle of it: who is called, a link,
	// emphasis. What the agent wrote looking like that comes escaped.
	mdCalled = regexp.MustCompile(`(?s)<(?:span|at)\b([^>]*)>(.*?)</(?:span|at)>`)
	mdLinked = regexp.MustCompile(`(?s)<a\b[^>]*\bhref=(?:"([^"]*)"|'([^']*)')[^>]*>(.*?)</a>`)
	mdNumber = regexp.MustCompile(`\b(?:itemid|id)="(\d+)"`)
	mdMarks  = strings.NewReplacer("<strong>", "**", "</strong>", "**", "<b>", "**", "</b>", "**", "<em>", "*", "</em>", "*", "<i>", "*", "</i>", "*", "<code>", "`", "</code>", "`")
	mdTag    = regexp.MustCompile(`</?(?:p|div|span|at|a|b|i|u|s|em|strong|code|pre|br|hr|ul|ol|li|h[1-6]|blockquote|table|thead|tbody|tr|t[dh]|img|del|su[bp])(?:\s[^>]*)?/?>`)

	// Markdown's own links: [words](address), <address>, and one by itself
	mdLinks = regexp.MustCompile(`(!?)\[([^\[\]\n]*(?:\[[^\[\]\n]*\][^\[\]\n]*)*)\]\(<?(https?://(?:[^\s()<>]|\([^\s()<>]*\))+)>?(?:\s+"[^"\n]*")?\)|<(https?://[^\s<>|]+)>|https?://[^\s<>\[\]|\x02“”‘’«»]+`)
	mdKept  = regexp.MustCompile("\x02(\\d+)\x02")
	mdBlock = regexp.MustCompile("(?s)```.*?(?:```|$)|``[^\n]+?``")
	mdCoded = regexp.MustCompile("\\[`([^`\\[\\]\n]+)`\\]\\((https?://(?:[^\\s()<>]|\\([^\\s()<>]*\\))+)\\)")
	// what Slack's reader of Markdown would take for emphasis in an address
	mdPlain = strings.NewReplacer("*", "%2A", "__", "_%5F", "~~", "~%7E", "`", "%60", "|", "%7C")
)

// markdown is an agent's Markdown as Slack's block for it, and as plain text; who
// says who is called. The block takes what Slack's text does: <, > and & escaped.
func markdown(s string, who func(itemid int, name string) string) (text string, blocks json.RawMessage) {
	var kept []string // what is Slack's own, out of the way of the rest
	keep := func(s string) string {
		kept = append(kept, s)
		return "\x02" + strconv.Itoa(len(kept)-1) + "\x02"
	}
	back := func(s string) string {
		return mdKept.ReplaceAllStringFunc(s, func(m string) string {
			if n, err := strconv.Atoi(strings.Trim(m, "\x02")); err == nil && n < len(kept) {
				return kept[n]
			}
			return ""
		})
	}
	words := func(s string) string { return html.UnescapeString(mdTag.ReplaceAllString(s, "")) }
	link := func(to, label string) string {
		label = strings.Join(strings.Fields(marks.ReplaceAllString(label, "")), " ")
		if strings.Contains(label, "\x02") { // somebody is called in it
			return label
		}
		if to = "<" + escape(mdPlain.Replace(to)); label != "" {
			to += "|" + escape(label)
		}
		return keep(to + ">")
	}
	s = strings.ReplaceAll(htmlBreak.ReplaceAllString(s, "\n"), "\x02", "")
	s = mdCalled.ReplaceAllStringFunc(s, func(m string) string {
		p := mdCalled.FindStringSubmatch(m)
		id := mdNumber.FindStringSubmatch(p[1])
		if id == nil {
			return p[2]
		}
		name := words(p[2])
		if n, err := strconv.Atoi(id[1]); err == nil && who != nil {
			if u := who(n, name); u != "" {
				return keep(mrkdwn([]any{obj{"type": "rich_text_section", "elements": []any{called(u)}}}))
			}
		}
		return keep("@" + escape(strings.TrimPrefix(name, "@")))
	})
	s = mdLinked.ReplaceAllStringFunc(s, func(m string) string {
		p := mdLinked.FindStringSubmatch(m)
		if to := html.UnescapeString(p[1] + p[2]); safeURL(to) {
			return link(to, words(p[3]))
		}
		return p[3]
	})
	s = words(mdMarks.Replace(s))
	links := func(s string) string {
		var b strings.Builder
		at := 0
		for _, m := range mdLinks.FindAllStringSubmatchIndex(s, -1) {
			whole := s[m[0]:m[1]]
			b.WriteString(s[at:m[0]])
			at = m[1]
			switch {
			case m[6] >= 0:
				if m[3] > m[2] && m[0] > 0 && isWord(s[m[0]-1]) { // "Look![here](…)": no picture
					b.WriteString("!")
				}
				b.WriteString(link(s[m[6]:m[7]], s[m[4]:m[5]]))
			case m[8] >= 0:
				b.WriteString(link(s[m[8]:m[9]], ""))
			case m[0] > 0 && (s[m[0]-1] == '<' || isWord(s[m[0]-1])):
				b.WriteString(whole)
			default:
				to := addressOnly(whole)
				if _, host, _ := strings.Cut(to, "://"); host != "" {
					b.WriteString(link(to, ""))
				} else {
					to = ""
				}
				b.WriteString(whole[len(to):])
			}
		}
		return b.String() + s[at:]
	}
	// code is as it is, but for what is a link's words: that goes without its marks
	s = between(s, mdBlock, func(s string) string { return mdCoded.ReplaceAllString(s, "[$1]($2)") })
	out := between(s, mdFence, links)
	blocks, _ = json.Marshal([]any{obj{"type": "markdown", "text": back(escape(out))}})
	return back(escape(strings.TrimSpace(marks.ReplaceAllString(out, "")))), blocks
}

// between is s with f done to what is between the matches of re.
func between(s string, re *regexp.Regexp, f func(string) string) string {
	var b strings.Builder
	at := 0
	for _, m := range re.FindAllStringIndex(s, -1) {
		b.WriteString(f(s[at:m[0]]))
		b.WriteString(s[m[0]:m[1]])
		at = m[1]
	}
	b.WriteString(f(s[at:]))
	return b.String()
}

func isWord(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// addressOnly is an address by itself without what the sentence has after it: its full stop,
// the end of a bold, the parenthesis it is in.
func addressOnly(s string) string {
	open, end := strings.Count(s, "("), strings.Count(s, ")")
	for s != "" {
		switch s[len(s)-1] {
		case '.', ',', ';', ':', '!', '?', '\'', '"', '*', '_', '~', '`':
		case ')':
			if open >= end {
				return s
			}
			end--
		default:
			return s
		}
		s = s[:len(s)-1]
	}
	return s
}
