package teams

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// Teams message HTML <-> Slack rich_text blocks.

const (
	mentionType = "http://schema.skype.com/Mention"
	replyType   = "http://schema.skype.com/Reply"
	emojiType   = "http://schema.skype.com/Emoji"
)

type obj = map[string]any

type style struct{ bold, italic, underline, strike, code bool }

func (s style) obj() obj {
	o := obj{}
	for k, on := range map[string]bool{"bold": s.bold, "italic": s.italic, "underline": s.underline, "strike": s.strike, "code": s.code} {
		if on {
			o[k] = true
		}
	}
	return o
}

// blockWriter collects rich_text elements; cur is the open section.
type blockWriter struct {
	gap     int // empty lines since the last paragraph
	out     []any
	cur     []any
	resolve func(itemid int, name string) string        // the mentioned Slack user, "" when unknown
	org     func(key string) (name, at string, ok bool) // the organisation's emoji
}

func (w *blockWriter) flush() {
	w.cur = trimBreaks(w.cur)
	if len(w.cur) > 0 {
		w.out = append(w.out, obj{"type": "rich_text_section", "elements": w.cur})
	}
	w.cur = nil
}

func textEl(s string, st style, link string) obj {
	o := obj{"type": "text", "text": s}
	if link != "" {
		o = obj{"type": "link", "url": link, "text": s}
	}
	if so := st.obj(); len(so) > 0 {
		o["style"] = so
	}
	return o
}

// trimBreaks drops the line breaks a paragraph ends (or starts) with.
func trimBreaks(els []any) []any {
	blank := func(e any) bool {
		o, _ := e.(obj)
		s, _ := o["text"].(string)
		return o["type"] == "text" && strings.TrimSpace(s) == ""
	}
	for len(els) > 0 && blank(els[len(els)-1]) {
		els = els[:len(els)-1]
	}
	for len(els) > 0 && blank(els[0]) {
		els = els[1:]
	}
	if n := len(els); n > 0 {
		if o, _ := els[n-1].(obj); o["type"] == "text" {
			o["text"] = strings.TrimRight(o["text"].(string), "\n")
		}
	}
	return els
}

func attr(n *html.Node, k string) string {
	for _, a := range n.Attr {
		if a.Key == k {
			return a.Val
		}
	}
	return ""
}

var spaces = regexp.MustCompile(`[ \t\r\n]+`)

func plain(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		switch {
		case n.Type == html.TextNode:
			b.WriteString(n.Data)
		case n.Data == "br":
			b.WriteByte('\n')
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return strings.ReplaceAll(b.String(), "\u00a0", " ")
}

func safeURL(u string) bool {
	l := strings.ToLower(strings.TrimSpace(u))
	return strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "mailto:")
}

func (w *blockWriter) children(n *html.Node, st style, link string) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		w.node(c, st, link)
	}
}

func (w *blockWriter) node(n *html.Node, st style, link string) {
	if n.Type == html.TextNode {
		s := spaces.ReplaceAllString(strings.ReplaceAll(n.Data, "\u00a0", " "), " ")
		if s == "" || (s == " " && len(w.cur) == 0) {
			return
		}
		if link == "" && strings.Contains(s, appLink) { // Teams leaves these as plain text
			for at := appLinkRe.FindStringIndex(s); at != nil; at = appLinkRe.FindStringIndex(s) {
				if at[0] > 0 {
					w.cur = append(w.cur, textEl(s[:at[0]], st, ""))
				}
				w.cur, s = append(w.cur, textEl(s[at[0]:at[1]], st, s[at[0]:at[1]])), s[at[1]:]
			}
			if s == "" {
				return
			}
		}
		w.cur = append(w.cur, textEl(s, st, link))
		return
	}
	if n.Type != html.ElementNode {
		w.children(n, st, link)
		return
	}
	switch n.Data {
	case "script", "style", "head":
	case "br":
		w.cur = append(w.cur, textEl("\n", style{}, ""))
	case "p", "div", "h1", "h2", "h3", "h4":
		if n.Data == "p" && blankLine(n) { // Teams' empty line
			w.gap++
			return
		}
		if n.Data[0] == 'h' && n.Data != "h4" && w.header(n) {
			return
		}
		if len(w.cur) > 0 {
			w.cur = append(trimBreaks(w.cur), textEl(strings.Repeat("\n", 1+w.gap), style{}, ""))
		}
		w.gap = 0
		if n.Data[0] == 'h' {
			st.bold = true
		}
		w.children(n, st, link)
		if len(w.cur) > 0 && n.NextSibling != nil {
			w.cur = append(w.cur, textEl("\n", style{}, ""))
		}
	case "b", "strong":
		st.bold = true
		w.children(n, st, link)
	case "i", "em":
		st.italic = true
		w.children(n, st, link)
	case "u", "ins":
		st.underline = true
		w.children(n, st, link)
	case "s", "strike", "del":
		st.strike = true
		w.children(n, st, link)
	case "code":
		st.code = true
		w.children(n, st, link)
	case "a":
		if u := attr(n, "href"); safeURL(u) {
			link = u
		}
		w.children(n, st, link)
	case "pre":
		w.flush()
		w.out = append(w.out, obj{"type": "rich_text_preformatted", "elements": []any{obj{"type": "text", "text": strings.Trim(plain(n), "\n")}}})
	case "ul", "ol":
		w.list(n, 0)
	case "hr":
		w.flush()
		w.out = append(w.out, obj{"type": "rich_text_divider"})
	case "table":
		if !w.table(n) {
			w.children(n, st, link)
		}
	case "blockquote":
		w.flush()
		q := &blockWriter{resolve: w.resolve, org: w.org}
		if attr(n, "itemtype") == replyType {
			q.quote(n)
		} else {
			q.children(n, st, link)
		}
		q.flush()
		if els := flat(q.out); len(els) > 0 {
			w.out = append(w.out, obj{"type": "rich_text_quote", "elements": els})
		}
	case "span":
		if attr(n, "itemtype") == mentionType {
			name := plain(n)
			id, err := strconv.Atoi(attr(n, "itemid"))
			if err == nil && w.resolve != nil {
				if u := w.resolve(id, name); u != "" {
					w.cur = append(w.cur, called(u))
					return
				}
			}
			st.bold = true
			w.cur = append(w.cur, textEl("@"+strings.TrimPrefix(name, "@"), st, link))
			return
		}
		w.children(n, st, link)
	case "tr":
		w.children(n, st, link)
		w.cur = append(w.cur, textEl("\n", style{}, ""))
	case "td", "th":
		w.children(n, st, link)
		w.cur = append(w.cur, textEl("  ", style{}, ""))
	case "video":
		if !playsHere(n) || quoted(n) { // else shown as a file (recorded.go); its text is for who can't play it
			w.cur = append(w.cur, textEl("🎬 "+say("Video clip", "Clipe de vídeo"), st, link))
		}
	case "img", "emoji":
		if key := attr(n, "itemid"); attr(n, "itemtype") == orgEmojiType && w.org != nil {
			if name, _, ok := w.org(key); ok {
				w.cur = append(w.cur, obj{"type": "emoji", "name": name})
				return
			}
		}
		if strings.Contains(attr(n, "itemtype"), "AMS") {
			return // shown as a file (media.go)
		}
		if src := attr(n, "src"); n.Data == "img" && attr(n, "itemtype") != emojiType && safeURL(src) {
			if pictureAt(src) != "" && !quoted(n) {
				return // shown as a file (media.go)
			}
			alt := attr(n, "alt")
			if alt == "" {
				alt = say("image", "imagem")
			}
			w.cur = append(w.cur, textEl("🖼 "+alt, st, src))
			return
		}
		if alt := attr(n, "alt"); alt != "" {
			if attr(n, "itemtype") != emojiType && n.Data != "emoji" {
				alt = "[" + alt + "]"
			}
			w.cur = append(w.cur, textEl(alt, st, link))
		}
	default:
		w.children(n, st, link)
	}
}

// quoted reports whether n is in something quoted, whose pictures aren't
// shown again.
func quoted(n *html.Node) bool {
	for ; n != nil; n = n.Parent {
		if n.Data == "blockquote" {
			return true
		}
	}
	return false
}

// quote is Teams' "reply with quote": who, then the preview.
func (w *blockWriter) quote(n *html.Node) {
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		switch attr(n, "itemprop") {
		case "mri":
			w.cur = append(w.cur, textEl(plain(n), style{bold: true}, ""), textEl("\n", style{}, ""))
			return
		case "preview":
			w.cur = append(w.cur, textEl(plain(n), style{}, ""))
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
}

// blankLine reports whether a paragraph is there for its space only.
func blankLine(n *html.Node) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		switch {
		case c.Type == html.TextNode && strings.TrimSpace(c.Data) == "":
		case c.Data == "br":
		default:
			return false
		}
	}
	return n.FirstChild != nil
}

// flat is what blocks say as the text of one, for a quote, which holds
// nothing else.
func flat(blocks []any) (els []any) {
	add := func(more []any) {
		if len(els) > 0 && len(more) > 0 {
			els = append(els, textEl("\n", style{}, ""))
		}
		els = append(els, more...)
	}
	for _, b := range blocks {
		o, _ := b.(obj)
		in, _ := o["elements"].([]any)
		switch o["type"] {
		case "rich_text_list":
			first, _ := o["offset"].(int)
			deep, _ := o["indent"].(int)
			for i, it := range in {
				mark := "• "
				if o["style"] == "ordered" {
					mark = strconv.Itoa(first+i+1) + ". "
				}
				item, _ := it.(obj)
				text, _ := item["elements"].([]any)
				add(append([]any{textEl(strings.Repeat("    ", deep)+mark, style{}, "")}, text...))
			}
		case "rich_text_preformatted":
			code, _ := in[0].(obj)["text"].(string)
			add([]any{textEl(code, style{code: true}, "")})
		case "table":
			for _, r := range o["rows"].([]any) {
				var line []any
				for i, c := range r.([]any) {
					if i > 0 {
						line = append(line, textEl("  ", style{}, ""))
					}
					parts, _ := c.(obj)["elements"].([]any)
					line = append(line, flat(parts)...)
				}
				add(line)
			}
		default:
			add(in)
		}
	}
	return els
}

func (w *blockWriter) list(n *html.Node, indent int) {
	w.flush()
	kind := "bullet"
	if n.Data == "ol" {
		kind = "ordered"
	}
	var items []any
	count := 0 // of the items before these
	if start, err := strconv.Atoi(attr(n, "start")); err == nil && start > 1 && kind == "ordered" {
		count = start - 1
	}
	emit := func() {
		if len(items) > 0 {
			l := obj{"type": "rich_text_list", "style": kind, "indent": indent, "elements": items}
			if kind == "ordered" && count > 0 {
				l["offset"] = count
			}
			w.out = append(w.out, l)
			count += len(items)
			items = nil
		}
	}
	for li := n.FirstChild; li != nil; li = li.NextSibling {
		if li.Type != html.ElementNode || li.Data != "li" {
			continue
		}
		it := &blockWriter{resolve: w.resolve, org: w.org}
		var nested []*html.Node
		for c := li.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode && (c.Data == "ul" || c.Data == "ol") {
				nested = append(nested, c)
				continue
			}
			it.node(c, style{}, "")
		}
		it.flush()
		for i, e := range it.out { // code and quotes stand between the items: a list only holds text
			o, _ := e.(obj)
			switch o["type"] {
			case "rich_text_section": // an item may only hold a nested list
				if i == 0 {
					items = append(items, o)
					continue
				}
			case "rich_text_list":
				in, _ := o["indent"].(int)
				o["indent"] = in + indent + 1
			}
			emit()
			w.out = append(w.out, o)
		}
		for _, c := range nested {
			emit()
			w.list(c, indent+1)
		}
	}
	emit()
}

// toSlack translates message content to rich_text blocks and the plain
// mrkdwn text that goes with them (notifications, search, mentions).
func toSlack(content string, resolve func(itemid int, name string) string) (text string, blocks json.RawMessage) {
	return toSlackWith(content, resolve, nil)
}

func toSlackWith(content string, resolve func(itemid int, name string) string, org func(string) (string, string, bool)) (text string, blocks json.RawMessage) {
	root, err := html.Parse(strings.NewReader(content))
	if err != nil {
		return content, nil
	}
	w := &blockWriter{resolve: resolve, org: org}
	w.children(root, style{}, "")
	w.flush()
	if len(w.out) == 0 {
		return "", nil
	}
	b, err := json.Marshal(blocksOf(w.out))
	if err != nil {
		return content, nil
	}
	return mrkdwn(w.out), b
}

// called is a mention of a person, a group, a channel or everybody.
func called(id string) obj {
	switch id[0] {
	case 'S':
		return obj{"type": "usergroup", "usergroup_id": id}
	case 'C', 'G', 'D':
		return obj{"type": "channel", "channel_id": id}
	case '!':
		return obj{"type": "broadcast", "range": id[1:]}
	}
	return obj{"type": "user", "user_id": id}
}

func escape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func mrkdwn(els []any) string {
	var parts []string
	inline := func(els []any) string {
		var b strings.Builder
		for _, e := range els {
			o := e.(obj)
			switch o["type"] {
			case "user":
				b.WriteString("<@" + o["user_id"].(string) + ">")
			case "usergroup":
				b.WriteString("<!subteam^" + o["usergroup_id"].(string) + ">")
			case "channel":
				b.WriteString("<#" + o["channel_id"].(string) + ">")
			case "broadcast":
				b.WriteString("<!" + o["range"].(string) + ">")
			case "link":
				b.WriteString("<" + o["url"].(string) + "|" + escape(o["text"].(string)) + ">")
			case "text":
				b.WriteString(escape(o["text"].(string)))
			case "emoji":
				b.WriteString(":" + o["name"].(string) + ":")
			}
		}
		return b.String()
	}
	for _, e := range els {
		o := e.(obj)
		in, _ := o["elements"].([]any)
		switch o["type"] {
		case "table":
			parts = append(parts, tableLines(o, func(cell []any) string { return inline(flat(cell)) })...)
		case "rich_text_divider":
		case "rich_text_list":
			for _, it := range in {
				parts = append(parts, "• "+inline(it.(obj)["elements"].([]any)))
			}
		case "rich_text_preformatted":
			parts = append(parts, "```"+inline(in)+"```")
		case "rich_text_quote":
			parts = append(parts, "> "+strings.ReplaceAll(inline(in), "\n", "\n> "))
		default:
			parts = append(parts, inline(in))
		}
	}
	return strings.Join(parts, "\n")
}

// person is a Slack user on the Teams side.
type person struct {
	MRI, Name string
	Kind      string   // "": a person; else one of Teams' other mentions
	URL       string   // a channel, which goes as a link
	Each      []person // a group Teams can't call here: these people instead
}

// slackEl is a rich_text element of any kind.
type slackEl struct {
	Type     string          `json:"type"`
	Text     string          `json:"text"`
	URL      string          `json:"url"`
	UserID   string          `json:"user_id"`
	GroupID  string          `json:"usergroup_id"`
	Channel  string          `json:"channel_id"`
	Range    string          `json:"range"` // a broadcast's
	Fallback string          `json:"fallback"`
	Name     string          `json:"name"`
	Unicode  string          `json:"unicode"`
	Indent   int             `json:"indent"`
	Level    int             `json:"level"` // a header's
	Offset   int             `json:"offset"`
	Style    json.RawMessage `json:"style"` // an object, or a list's kind
	Elements []slackEl       `json:"elements"`
}

// slackBlock is a block of a message: rich text, or one of those that stand
// between its parts.
type slackBlock struct {
	Type     string          `json:"type"`
	Elements json.RawMessage `json:"elements"`
	Text     json.RawMessage `json:"text"` // a header's
	Level    int             `json:"level"`
	Rows     [][]struct {
		Text     string    `json:"text"`
		Elements []slackEl `json:"elements"`
	} `json:"rows"` // a table's
	Columns []struct {
		Align string `json:"align"`
	} `json:"column_settings"`
	URL      string `json:"image_url"` // a GIF's
	Alt      string `json:"alt_text"`
	W        int    `json:"image_width"`
	H        int    `json:"image_height"`
	Animated bool   `json:"is_animated"`
}

var shortcode = regexp.MustCompile(`:[a-z0-9_+'-]+(?:::skin-tone-[2-6])?:`)

// toTeams translates the composer's blocks to Teams' message HTML and its
// mentions property.
func toTeams(blocks json.RawMessage, text string, who func(slackID string) (person, bool), emoji func(name string) string) (string, []Mention) {
	var bs []slackBlock
	if json.Unmarshal(blocks, &bs) != nil || len(bs) == 0 {
		return "<p>" + strings.ReplaceAll(html.EscapeString(text), "\n", "<br>") + "</p>", nil
	}
	var mentions []Mention
	inline := func(els []slackEl) string {
		var b strings.Builder
		for _, e := range els {
			s := ""
			switch e.Type {
			case "text":
				s = strings.ReplaceAll(html.EscapeString(e.Text), "\n", "<br>")
			case "link":
				t := e.Text
				if t == "" {
					t = e.URL
				}
				s = html.EscapeString(t)
				if safeURL(e.URL) {
					s = `<a href="` + html.EscapeString(e.URL) + `">` + s + "</a>"
				}
			case "emoji":
				s = emoji(e.Name)
			case "user", "usergroup", "channel", "broadcast":
				id, plainly := e.UserID, "@"+e.UserID
				switch e.Type {
				case "usergroup":
					id, plainly = e.GroupID, "@grupo"
				case "channel":
					id, plainly = e.Channel, "#canal"
				case "broadcast":
					id, plainly = "!"+e.Range, "@"+e.Range
				}
				p, ok := who(id)
				call := func(p person) string {
					kind := p.Kind
					if kind == "" {
						kind = "person"
					}
					n := len(mentions)
					mentions = append(mentions, Mention{Type: mentionType, ItemID: n, MRI: p.MRI, MentionType: kind, DisplayName: p.Name})
					return `<span itemscope="" itemtype="` + mentionType + `" itemid="` + strconv.Itoa(n) + `">` + html.EscapeString(p.Name) + "</span>"
				}
				switch {
				case !ok && p.Name != "":
					s = html.EscapeString(p.Name)
				case !ok: // never dropped: the reader sees who was meant
					s = html.EscapeString(plainly)
				case p.URL != "":
					s = `<a href="` + html.EscapeString(p.URL) + `">` + html.EscapeString(p.Name) + "</a>"
				case len(p.Each) > 0:
					var each []string
					for _, one := range p.Each {
						each = append(each, call(one))
					}
					s = html.EscapeString(p.Name) + " (" + strings.Join(each, ", ") + ")"
				default:
					s = call(p)
				}
			default: // a date, a color…
				if s = html.EscapeString(e.Text); s == "" {
					s = html.EscapeString(e.Fallback)
				}
			}
			var st struct{ Bold, Italic, Underline, Strike, Code bool }
			_ = json.Unmarshal(e.Style, &st)
			for _, t := range []struct {
				on  bool
				tag string
			}{{st.Code, "code"}, {st.Strike, "s"}, {st.Underline, "u"}, {st.Italic, "em"}, {st.Bold, "strong"}} {
				if t.on {
					s = "<" + t.tag + ">" + s + "</" + t.tag + ">"
				}
			}
			b.WriteString(s)
		}
		return b.String()
	}
	var out strings.Builder
	titled := func(level int, s string) {
		if s != "" {
			h := "h" + strconv.Itoa(min(max(level, 1), 3))
			out.WriteString("<" + h + ">" + s + "</" + h + ">")
		}
	}
	rich := func(els []slackEl) {
		for _, e := range els {
			switch e.Type {
			case "rich_text_list":
				tag := "ul"
				if string(e.Style) == `"ordered"` {
					tag = "ol"
				}
				open, end := "<"+tag+">", "</"+tag+">"
				if tag == "ol" && e.Offset > 0 {
					open = `<ol start="` + strconv.Itoa(e.Offset+1) + `">`
				}
				for i := 0; i < e.Indent; i++ { // a nested list stands inside its own item
					open, end = "<"+tag+"><li>"+open, end+"</li></"+tag+">"
				}
				out.WriteString(open)
				for _, it := range e.Elements {
					out.WriteString("<li>" + inline(it.Elements) + "</li>")
				}
				out.WriteString(end)
			case "rich_text_preformatted":
				var t strings.Builder
				for _, x := range e.Elements {
					t.WriteString(x.Text)
				}
				out.WriteString("<pre><code>" + strings.ReplaceAll(html.EscapeString(t.String()), "\n", "<br>") + "</code></pre>")
			case "rich_text_quote":
				out.WriteString("<blockquote>" + inline(e.Elements) + "</blockquote>")
			case "rich_text_divider":
				out.WriteString("<hr>")
			case "rich_text_header":
				titled(e.Level, inline(e.Elements))
			default:
				if s := inline(e.Elements); s != "" {
					out.WriteString("<p>" + s + "</p>")
				}
			}
		}
	}
	other := false
	for _, b := range bs {
		switch b.Type {
		case "rich_text":
			var els []slackEl
			_ = json.Unmarshal(b.Elements, &els)
			rich(els)
		case "header":
			var t struct{ Text string }
			_ = json.Unmarshal(b.Text, &t)
			titled(b.Level, shortcode.ReplaceAllStringFunc(html.EscapeString(t.Text), func(s string) string {
				return emoji(strings.Trim(s, ":"))
			}))
		case "divider":
			out.WriteString("<hr>")
		case "table":
			out.WriteString("<table><tbody>")
			for _, r := range b.Rows {
				out.WriteString("<tr>")
				for i, c := range r {
					open := "<td>"
					if i < len(b.Columns) && (b.Columns[i].Align == "center" || b.Columns[i].Align == "right") {
						open = `<td style="text-align:` + b.Columns[i].Align + `">`
					}
					out.WriteString(open + html.EscapeString(c.Text))
					rich(c.Elements)
					out.WriteString("</td>")
				}
				out.WriteString("</tr>")
			}
			out.WriteString("</tbody></table>")
		case "image":
			if g := (gif{url: b.URL, title: b.Alt, w: b.W, h: b.H}); b.Animated && isGiphy(b.URL) {
				out.WriteString(g.shown().html())
			}
		default:
			other = other || len(b.Text) > 0
		}
	}
	if text != "" && (other || out.Len() == 0) { // made of more than a person writes: a card's words are in its text
		return toTeams(nil, text, who, emoji)
	}
	return out.String(), mentions
}

var appLinkRe = regexp.MustCompile(regexp.QuoteMeta(appLink) + `[a-z]+/[A-Za-z0-9%:@._/-]+(?:\?parentMessageId=[0-9]+)?`)
