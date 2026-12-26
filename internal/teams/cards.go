package teams

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/some-du6e/clack/internal/emoji"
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
			w.title(str(body, "title"))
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

	// the same as blocks, which is what shows: the texts above are for
	// notifications and search
	blocks  []any
	buttons []any
	asks    []string // buttons that only the app behind the card can answer
}

func mrkdwnObj(s string) obj { return obj{"type": "mrkdwn", "text": s} }

// block adds a paragraph. Those in a row are one block, close together.
func (w *cardWriter) block(kind, s string) {
	for _, part := range split(s, 2900) { // Slack's limit for a text is 3000
		if n := len(w.blocks); n > 0 {
			last, _ := w.blocks[n-1].(obj)
			if t, ok := last["text"].(obj); ok && kind == "section" && last["type"] == "section" && len(t["text"].(string))+len(part) < 2900 {
				t["text"] = t["text"].(string) + "\n" + part
				continue
			}
		}
		if kind == "context" {
			w.blocks = append(w.blocks, obj{"type": "context", "elements": []any{mrkdwnObj(part)}})
			continue
		}
		w.blocks = append(w.blocks, obj{"type": "section", "text": mrkdwnObj(part)})
	}
}

// split cuts s in pieces of at most n bytes, at line ends where it can.
func split(s string, n int) (out []string) {
	for len(s) > n {
		cut := strings.LastIndexByte(s[:n], '\n')
		if cut <= 0 {
			for cut = n; cut > 0 && !utf8.RuneStart(s[cut]); cut-- {
			}
		}
		out, s = append(out, s[:cut]), strings.TrimPrefix(s[cut:], "\n")
	}
	if s != "" {
		out = append(out, s)
	}
	return out
}

// title is the card's first line.
func (w *cardWriter) title(s string) {
	if w.a.Title = cardText(s); w.a.Title != "" {
		w.block("section", boldLine(w.a.Title))
	}
}

// boldLine is s in bold, unless something in it already is.
func boldLine(s string) string {
	if s == "" || strings.ContainsAny(s, "*\n") {
		return s
	}
	return "*" + s + "*"
}

// submit is a button only the app that posted the card can answer.
func (w *cardWriter) submit(name string) {
	if name = strings.TrimSpace(name); name != "" {
		w.asks = append(w.asks, name)
	}
}

func (w *cardWriter) say(s string) {
	if s = cardText(s); s != "" {
		w.lines = append(w.lines, s)
		w.block("section", s)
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
	if len(w.buttons) < 20 {
		w.buttons = append(w.buttons, obj{"type": "button", "action_id": "tack_url" + strconv.Itoa(len(w.buttons)), "url": u, "text": obj{"type": "plain_text", "text": named(clip(name, 60)), "emoji": true}})
	}
}

func (w *cardWriter) fact(k, v string) {
	k, v = cardText(strings.TrimSuffix(k, ":")), cardText(v)
	if k == "" && v == "" {
		return
	}
	w.a.Fields = append(w.a.Fields, slack.AttachmentField{Title: k, Value: v, Short: len(v) <= 40})
	f := mrkdwnObj(clip(strings.TrimSpace(boldLine(k)+"\n"+v), 1990))
	if n := len(w.blocks); n > 0 {
		last, _ := w.blocks[n-1].(obj)
		if fs, ok := last["fields"].([]any); ok && len(fs) < 10 { // Slack's limit
			last["fields"] = append(fs, f)
			return
		}
	}
	w.blocks = append(w.blocks, obj{"type": "section", "fields": []any{f}})
}

func (w *cardWriter) done() (slack.Attachment, bool) {
	a := w.a
	if len(w.links) > 0 {
		w.lines = append(w.lines, strings.Join(w.links, "  •  "))
	}
	a.Text = strings.Join(w.lines, "\n")
	if len(w.asks) > 0 {
		w.block("context", "No Teams: "+escape(strings.Join(w.asks, "  ·  ")))
		w.buttons = append(w.buttons, obj{"type": "button", "action_id": openCard, "value": openCard, "text": obj{"type": "plain_text", "text": "Responder no Teams", "emoji": true}})
	}
	if len(w.buttons) > 0 {
		w.blocks = append(w.blocks, obj{"type": "actions", "elements": w.buttons})
	}
	if len(w.blocks) > 0 {
		for i, b := range w.blocks {
			b.(obj)["block_id"] = "tack" + strconv.Itoa(i)
		}
		a.Blocks, _ = json.Marshal(w.blocks)
	}
	a.Fallback = a.Title
	if a.Fallback == "" {
		a.Fallback, _, _ = strings.Cut(a.Text, "\n")
	}
	return a, a.Title != "" || a.Text != "" || len(a.Fields) > 0
}

func (w *cardWriter) connector(c map[string]any) {
	w.a.Color = strings.TrimPrefix(str(c, "themeColor"), "#")
	w.title(str(c, "title"))
	if t := str(c, "text"); t != "" {
		w.say(t)
	} else if w.a.Title == "" {
		w.say(str(c, "summary"))
	}
	action := func(l any) {
		for _, x := range items(l) {
			ts := items(x["targets"])
			if len(ts) == 0 {
				w.submit(str(x, "name"))
				continue
			}
			w.link(str(x, "name"), str(ts[0], "uri"))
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
	if v, ok := o["isVisible"].(bool); ok && !v {
		return
	}
	if o["separator"] == true && len(w.blocks) > 0 {
		w.blocks = append(w.blocks, obj{"type": "divider"})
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
			w.title(t)
		case bold && t != "" && !strings.ContainsAny(t, "*\n"):
			s := boldLine(cardText(t))
			w.lines = append(w.lines, s)
			w.block("section", s)
		case o["isSubtle"] == true && cardText(t) != "":
			w.lines = append(w.lines, cardText(t))
			w.block("context", cardText(t))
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
			w.say(strings.Join(cells, "  |  "))
		}
	}
	for _, k := range []string{"body", "items", "columns"} {
		for _, x := range items(o[k]) {
			w.adaptive(x)
		}
	}
	for _, x := range append(items(o["actions"]), items([]any{o["selectAction"]})...) {
		switch str(x, "type") {
		case "Action.OpenUrl":
			w.link(str(x, "title"), str(x, "url"))
		case "Action.Submit", "Action.Execute", "Action.ShowCard":
			w.submit(str(x, "title"))
		}
	}
}

var (
	mdLink = regexp.MustCompile(`\[([^\]\n]+)\]\((https?://[^)\s]+)\)`)
	mdBold = regexp.MustCompile(`\*\*([^*\n]+)\*\*|__([^_\n]+)__`)
	tag    = regexp.MustCompile(`</?[a-zA-Z][^>]*>`)
)

// openCard is the button that shows a card in Teams, where its app answers.
const openCard = "tack_card"

var (
	mdHead   = regexp.MustCompile(`(?m)^[ \t]*#{1,6}[ \t]+(.+?)[ \t]*#*[ \t]*$`)
	mdItem   = regexp.MustCompile(`(?m)^([ \t]*)[-*+][ \t]+`)
	mdItalic = regexp.MustCompile(`(^|[^*\w])\*([^*\s][^*\n]*?)\*([^*\w]|$)`)
	mdStrike = regexp.MustCompile(`~~([^~\n]+)~~`)
	mdEscape = regexp.MustCompile("\\\\([\\\\`*_{}\\[\\]()#+.!|<>~-])")
	mdBlank  = regexp.MustCompile(`\n[ \t]*\n[ \t\n]*`)
	cardTime = regexp.MustCompile(`\{\{(DATE|TIME)\(([^,)\s]+)\s*(?:,\s*(\w+)\s*)?\)\}\}`)
)

// kept is where an escaped character waits while the marks are read: a
// private rune, one for each ASCII character.
const kept = 0xE100

// cardText is a card's text, Markdown or HTML, as Slack's mrkdwn.
func cardText(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	s = cardTime.ReplaceAllStringFunc(s, func(m string) string {
		p := cardTime.FindStringSubmatch(m)
		at, err := time.Parse(time.RFC3339, p[2])
		switch {
		case err != nil:
			return m
		case p[1] == "TIME":
			return at.Local().Format("15:04")
		}
		return at.Local().Format("02/01/2006")
	})
	s = mdEscape.ReplaceAllStringFunc(s, func(m string) string { return string(rune(kept + int(m[1]))) })
	if tag.MatchString(s) {
		s, _ = toSlack(mdLink.ReplaceAllString(s, `<a href="$2">$1</a>`), func(int, string) string { return "" })
	} else {
		s = mdLink.ReplaceAllString(escape(s), "<$2|$1>")
	}
	s = mdItem.ReplaceAllString(s, "$1• ")
	s = mdItalic.ReplaceAllString(s, "${1}_${2}_$3")
	s = mdBold.ReplaceAllString(s, "*$1$2*")
	s = mdStrike.ReplaceAllString(s, "~$1~")
	s = mdHead.ReplaceAllStringFunc(s, func(m string) string {
		return boldLine(mdHead.FindStringSubmatch(m)[1])
	})
	s = mdBlank.ReplaceAllString(s, "\n")
	s = strings.Map(func(r rune) rune {
		if r >= kept && r < kept+0x80 {
			return r - kept
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

// named is s with its emoji by name, as a button's text has them.
func named(s string) string {
	var out strings.Builder
	rs := []rune(s)
	for i := 0; i < len(rs); {
		if name, end, ok := emoji.MatchUnicode(rs, i); ok && end > i {
			out.WriteString(":" + name + ":")
			i = end
			continue
		}
		out.WriteRune(rs[i])
		i++
	}
	return out.String()
}

func clip(s string, n int) string {
	if rs := []rune(s); len(rs) > n {
		return string(rs[:n-1]) + "…"
	}
	return s
}

// openInTeams shows a card's message in Teams, signed in as here.
func (b *Bridge) openInTeams(ch, ts string) {
	conv, ok := b.convOf(ch)
	if !ok || b.OpenCall == nil {
		return
	}
	id := teamsID(ts)
	link := "https://teams.microsoft.com/l/message/" + url.PathEscape(conv) + "/" + id
	if m, ok := b.sess.World.Message(ch, ts); ok && m.ThreadTS != "" && m.ThreadTS != ts {
		link += "?parentMessageId=" + teamsID(m.ThreadTS)
	}
	b.OpenCall(link)
}
