package teams

import (
	"encoding/base64"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/some-du6e/clack/internal/slack"
)

// cards are a message's app cards as Slack attachments: the coloured bar,
// the title, the text and the facts that alarms and pipelines post.
func cards(m rawMessage) []slack.Attachment {
	var list []json.RawMessage
	inner(m.Properties["cards"], &list)
	for _, s := range swift.FindAllStringSubmatch(m.Content, -1) {
		raw, err := base64.StdEncoding.DecodeString(s[1])
		if err != nil {
			continue
		}
		var a struct {
			Attachments []json.RawMessage `json:"attachments"`
		}
		if json.Unmarshal(raw, &a) == nil {
			list = append(list, a.Attachments...)
		}
	}
	var out []slack.Attachment
	for _, raw := range list {
		var c struct {
			ContentType string          `json:"contentType"`
			Content     json.RawMessage `json:"content"`
		}
		var body map[string]any
		if json.Unmarshal(raw, &c) != nil {
			continue
		}
		if inner(c.Content, &body); body == nil {
			continue
		}
		w := cardWriter{}
		switch {
		case strings.Contains(c.ContentType, "o365connector"), body["@type"] == "MessageCard", body["sections"] != nil:
			w.connector(body)
		case strings.Contains(c.ContentType, "adaptive"), body["type"] == "AdaptiveCard":
			w.adaptive(body)
		default: // hero, thumbnail and the like
			w.a.Title = str(body, "title")
			w.say(str(body, "subtitle"))
			w.say(str(body, "text"))
			for _, x := range items(body["buttons"]) {
				if str(x, "type") == "openUrl" {
					w.link(str(x, "title"), str(x, "value"))
				}
			}
		}
		if a, ok := w.done(); ok {
			a.ID = len(out) + 1
			out = append(out, a)
		}
	}
	return out
}

var swift = regexp.MustCompile(`<Swift[^>]*\sb64="([A-Za-z0-9+/=]+)"`)

func str(o map[string]any, k string) string { s, _ := o[k].(string); return strings.TrimSpace(s) }

func items(v any) []map[string]any {
	l, _ := v.([]any)
	var out []map[string]any
	for _, x := range l {
		if o, ok := x.(map[string]any); ok {
			out = append(out, o)
		}
	}
	return out
}

type cardWriter struct {
	a     slack.Attachment
	lines []string
	links []string
}

func (w *cardWriter) say(s string) {
	if s = cardText(s); s != "" {
		w.lines = append(w.lines, s)
	}
}

func (w *cardWriter) link(name, u string) {
	if !safeURL(u) {
		return
	}
	if name == "" {
		name = u
	}
	w.links = append(w.links, "<"+u+"|"+escape(name)+">")
}

func (w *cardWriter) fact(k, v string) {
	k, v = cardText(strings.TrimSuffix(k, ":")), cardText(v)
	if k == "" && v == "" {
		return
	}
	w.a.Fields = append(w.a.Fields, slack.AttachmentField{Title: k, Value: v, Short: len(v) <= 40})
}

func (w *cardWriter) done() (slack.Attachment, bool) {
	a := w.a
	if len(w.links) > 0 {
		w.lines = append(w.lines, strings.Join(w.links, "  •  "))
	}
	a.Text = strings.Join(w.lines, "\n")
	a.Fallback = a.Title
	if a.Fallback == "" {
		a.Fallback, _, _ = strings.Cut(a.Text, "\n")
	}
	return a, a.Title != "" || a.Text != "" || len(a.Fields) > 0
}

func (w *cardWriter) connector(c map[string]any) {
	w.a.Color = strings.TrimPrefix(str(c, "themeColor"), "#")
	w.a.Title = cardText(str(c, "title"))
	if t := str(c, "text"); t != "" {
		w.say(t)
	} else if w.a.Title == "" {
		w.say(str(c, "summary"))
	}
	action := func(l any) {
		for _, x := range items(l) {
			for _, t := range items(x["targets"]) {
				w.link(str(x, "name"), str(t, "uri"))
				break
			}
		}
	}
	for _, s := range items(c["sections"]) {
		for _, k := range []string{"title", "activityTitle", "activitySubtitle", "activityText", "text"} {
			w.say(str(s, k))
		}
		for _, f := range items(s["facts"]) {
			w.fact(str(f, "name"), str(f, "value"))
		}
		action(s["potentialAction"])
	}
	action(c["potentialAction"])
}

var cardColors = map[string]string{"attention": "e01e5a", "warning": "ecb22e", "good": "2eb67d", "accent": "1264a3"}

func (w *cardWriter) adaptive(o map[string]any) {
	if c := cardColors[strings.ToLower(str(o, "style"))]; c != "" && w.a.Color == "" {
		w.a.Color = c
	}
	switch str(o, "type") {
	case "TextBlock":
		t := str(o, "text")
		if c := cardColors[strings.ToLower(str(o, "color"))]; c != "" && w.a.Color == "" {
			w.a.Color = c
		}
		bold := strings.EqualFold(str(o, "weight"), "bolder")
		big := strings.Contains(strings.ToLower(str(o, "size")), "large") || strings.EqualFold(str(o, "size"), "medium")
		switch {
		case w.a.Title == "" && len(w.lines) == 0 && (bold || big):
			w.a.Title = cardText(t)
		case bold && t != "" && !strings.ContainsAny(t, "*\n"):
			w.lines = append(w.lines, "*"+cardText(t)+"*")
		default:
			w.say(t)
		}
	case "RichTextBlock":
		var b strings.Builder
		l, _ := o["inlines"].([]any)
		for _, x := range l {
			switch x := x.(type) {
			case string:
				b.WriteString(x)
			case map[string]any:
				s, _ := x["text"].(string)
				b.WriteString(s)
			}
		}
		w.say(b.String())
	case "FactSet":
		for _, f := range items(o["facts"]) {
			w.fact(str(f, "title"), str(f, "value"))
		}
	case "Table":
		for _, r := range items(o["rows"]) {
			var cells []string
			for _, c := range items(r["cells"]) {
				in := cardWriter{a: slack.Attachment{Title: "x"}}
				for _, x := range items(c["items"]) {
					in.adaptive(x)
				}
				cells = append(cells, strings.Join(in.lines, " "))
			}
			w.lines = append(w.lines, strings.Join(cells, "  |  "))
		}
	}
	for _, k := range []string{"body", "items", "columns"} {
		for _, x := range items(o[k]) {
			w.adaptive(x)
		}
	}
	for _, x := range append(items(o["actions"]), items([]any{o["selectAction"]})...) {
		if str(x, "type") == "Action.OpenUrl" {
			w.link(str(x, "title"), str(x, "url"))
		}
	}
}

var (
	mdLink = regexp.MustCompile(`\[([^\]\n]+)\]\((https?://[^)\s]+)\)`)
	mdBold = regexp.MustCompile(`\*\*([^*\n]+)\*\*|__([^_\n]+)__`)
	tag    = regexp.MustCompile(`</?[a-zA-Z][^>]*>`)
)

// cardText is a card's text, Markdown or HTML, as Slack's mrkdwn.
func cardText(s string) string {
	if tag.MatchString(s) {
		t, _ := toSlack(mdLink.ReplaceAllString(s, `<a href="$2">$1</a>`), func(int, string) string { return "" })
		return strings.TrimSpace(mdBold.ReplaceAllString(t, "*$1$2*"))
	}
	s = escape(strings.ReplaceAll(s, "\r", ""))
	s = mdLink.ReplaceAllString(s, "<$2|$1>")
	return strings.TrimSpace(mdBold.ReplaceAllString(s, "*$1$2*"))
}
