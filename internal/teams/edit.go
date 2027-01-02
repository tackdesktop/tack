package teams

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"

	"golang.org/x/net/html"

	"github.com/some-du6e/clack/internal/slack"
)

// Editing replaces the whole message in Teams: text, title, files, all of it.
// The editor here has only the text, so the rest is read first and sent
// again.

func (r *Remote) one(ctx context.Context, conv, id string) (rawMessage, error) {
	var m rawMessage
	err := r.do(ctx, "mensagem", http.MethodGet, audIC3, r.conversation(conv, "")+"/messages/"+url.PathEscape(id)+"?view=msnp24Equivalent", nil, &m)
	if err == nil && m.ID != id {
		err = errNotThatOne
	}
	return m, err
}

var errNotThatOne = errors.New("teams: a mensagem a editar não veio")

// edited is what to send so that old reads as content, with the parts of old
// the editor doesn't show. was is what it showed.
func edited(old rawMessage, was, content string) (string, obj, error) {
	return editedWith(old, was, content, nil)
}

// editedWith is edited with the pictures and the documents that files leaves it.
func editedWith(old rawMessage, was, content string, files *refiling) (string, obj, error) {
	props := obj{}
	switch old.MessageType {
	case "RichText/Html", "RichText", "Text", "":
	default: // a kind of its own, which an edit would undo
		return "", nil, errNotHere
	}
	if err := resendable(old); err != nil {
		return "", nil, err
	}
	if strings.Contains(old.Content, "<table") && old.MessageType != "Text" {
		var ok bool
		if content, ok = tabled(old.Content, content); !ok {
			return "", nil, errors.New("teams: mensagem com tabela não pode ser editada aqui")
		}
	}
	for _, k := range []string{"files", "importance"} {
		if raw := old.Properties[k]; len(raw) > 0 && string(raw) != "null" {
			props[k] = asText(raw)
		}
	}
	subject := ""
	_ = json.Unmarshal(old.Properties["subject"], &subject)
	rest, forwards := old.forwards()
	content, ok := headed(rest, content)
	if !ok {
		return "", nil, errors.New("teams: mensagem com link ou menção no título não pode ser editada aqui")
	}
	if len(forwards) > 0 {
		maps.Copy(props, forwardProps(old))
		if subject != "" { // the forwarded message's
			props["subject"], subject = subject, ""
		}
	}
	if subject != "" { // shown as a first line in bold
		subject, content = titled(content, subject)
		props["subject"] = subject
	}
	quotes, pictures := partsOf(old)
	if slices.ContainsFunc(pictures, func(n *html.Node) bool { return n.Data == "video" && !playsHere(n) }) { // shown as words, and would be saved as them
		return "", nil, errors.New("teams: mensagem com vídeo que não toca aqui não pode ser editada aqui")
	}
	missing := ""
	kept := false
	for _, q := range quotes {
		if next, ok := swapQuote(content, q); ok {
			content, kept = next, true
		} else if _, shown := swapQuote(was, q); !shown { // it was never in the editor: nobody took it out
			missing, kept = missing+outer(q), true
		}
	}
	if raw := old.Properties["qtdMsgs"]; kept && len(raw) > 0 && string(raw) != "null" {
		props["qtdMsgs"] = asText(raw)
	}
	content = missing + content
	if files != nil {
		left, docs := files.pictures(pictures), files.documents(old)
		if content == "" && len(left) == 0 && (docs == "" || docs == "[]") {
			return "", nil, errNoSuchFile // all that was to stay has gone since
		}
		content += strings.Join(left, "")
		if docs != "" {
			props["files"] = docs
		}
		pictures = nil
	}
	for _, p := range pictures {
		content += "<p>" + outer(p) + "</p>"
	}
	for _, f := range forwards { // what it forwards stays at its end
		content += uncalled.ReplaceAllString(f.raw, "$1")
	}
	return content, props, nil
}

// tabled puts back in content the tables of old as Teams has them, with their colours and
// widths: the editor keeps them after the text. ok is false when one of them would be lost
// or changed: it is shown as lines, or text comes after it, or it calls somebody or has a
// picture.
func tabled(old, content string) (_ string, ok bool) {
	was, now := bodyOf(old), bodyOf(content)
	if was == nil || now == nil {
		return "", false
	}
	var tables []*html.Node
	for c := was.FirstChild; c != nil; c = c.NextSibling {
		switch {
		case c.Type == html.ElementNode && c.Data == "table":
			if !(&blockWriter{}).table(c) {
				return "", false
			}
			for n := range c.Descendants() {
				if n.Type == html.ElementNode && (n.Data == "img" || n.Data == "video" || n.Data == "blockquote" || attr(n, "itemtype") != "") {
					return "", false
				}
			}
			tables = append(tables, c)
		case strings.Contains(outer(c), "<table"), len(tables) > 0 && (strings.TrimSpace(said(c)) != "" || strings.Contains(outer(c), "<img")):
			return "", false
		}
	}
	var out strings.Builder
	for c := now.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Data == "table" {
			if len(tables) == 0 {
				return "", false
			}
			out.WriteString(outer(tables[0]))
			tables = tables[1:]
			continue
		}
		out.WriteString(outer(c))
	}
	return out.String(), len(tables) == 0
}

// headed puts back in content the titles of old that have links, which the
// editor has as plain text. ok is false when one of them may have changed, or
// calls somebody: it would lose that.
func headed(old, content string) (_ string, ok bool) {
	titles := func(body *html.Node) (out []*html.Node) {
		if body == nil {
			return nil
		}
		for n := range body.Descendants() {
			if n.Type == html.ElementNode && (n.Data == "h1" || n.Data == "h2" || n.Data == "h3") {
				out = append(out, n)
			}
		}
		return out
	}
	linked := func(h *html.Node) bool { return strings.Contains(outer(h), "<a ") }
	were, body := titles(bodyOf(old)), bodyOf(content)
	if slices.ContainsFunc(were, func(h *html.Node) bool { return strings.Contains(outer(h), mentionType) }) {
		return "", false
	}
	if !slices.ContainsFunc(were, linked) {
		return content, true
	}
	now, gone := titles(body), []*html.Node(nil)
	words := func(n *html.Node) string { return squeezed(said(n)) }
	alike := map[string]int{}
	for _, h := range were {
		alike[words(h)]++
	}
	from, kept := 0, 0
	for _, h := range were {
		i := slices.IndexFunc(now[from:], func(n *html.Node) bool { return words(n) == words(h) })
		if i < 0 {
			if linked(h) {
				gone = append(gone, h)
			}
			continue
		}
		n := now[from+i]
		from, kept = from+i+1, kept+1
		if linked(h) {
			for n.FirstChild != nil {
				n.RemoveChild(n.FirstChild)
			}
			for c := h.FirstChild; c != nil; c = h.FirstChild {
				h.RemoveChild(c)
				n.AppendChild(c)
			}
		}
	}
	for _, h := range gone { // it was taken out, unless there is another it may have become
		if kept < len(now) || alike[words(h)] > 1 {
			return "", false
		}
	}
	return inside(body), true
}

// uncalled is a mention in what a message forwards: its number is of a list
// that an edit writes anew, and it calls nobody.
var uncalled = regexp.MustCompile(`(?s)<span[^>]*itemtype="` + regexp.QuoteMeta(mentionType) + `"[^>]*>(.*?)</span>`)

// carded reports whether m has a card, shown as one here or not.
func carded(m rawMessage) bool {
	var list []json.RawMessage
	inner(m.Properties["cards"], &list)
	return len(list) > 0 || len(cards(m)) > 0
}

// resendable says why m can't be sent again with a change: an edit would leave it
// without what makes it a meeting, an email or a card.
func resendable(m rawMessage) error {
	if _, _, meets := m.meeting(""); meets || carded(m) {
		return errors.New("teams: mensagem com cartão não pode ser editada aqui")
	}
	if _, _, mail := m.email(); mail {
		return errors.New("teams: e-mail não pode ser editado")
	}
	return nil
}

// sameProps are the properties to send again when the text stays as it is.
func sameProps(old rawMessage) obj {
	props := obj{}
	for _, k := range []string{"files", "links", "importance", "subject", "title", "mentions", "qtdMsgs"} {
		if raw := old.Properties[k]; len(raw) > 0 && string(raw) != "null" {
			props[k] = asText(raw)
		}
	}
	maps.Copy(props, forwardProps(old))
	return props
}

// rewriting waits for a message's turn to be read and sent again: two changes at
// once would undo one.
func (b *Bridge) rewriting(conv, ts string) (done func()) {
	turn, _ := b.rewrites.LoadOrStore(conv+" "+ts, &sync.Mutex{})
	turn.(*sync.Mutex).Lock()
	return turn.(*sync.Mutex).Unlock
}

// TakeFile takes a file out of a message of the viewer's. A document stays in
// their OneDrive.
func (b *Bridge) TakeFile(ch, ts string, f slack.File) error {
	conv, ok := b.convOf(ch)
	if !ok {
		return logged(errNotHere)
	}
	ctx, cancel := b.writing()
	defer cancel()
	defer b.rewriting(conv, ts)()
	old, err := b.remote.one(ctx, conv, teamsID(ts))
	if err != nil {
		return logged(err)
	}
	if err := resendable(old); err != nil {
		return logged(err)
	}
	content, props, err := without(old, f)
	if err != nil {
		return logged(err)
	}
	return logged(b.remote.edit(ctx, conv, teamsID(ts), content, nil, props))
}

var errNoSuchFile = errors.New("teams: o arquivo não está mais na mensagem")

// without is what to send so that old has no f. Its place in the list isn't f's
// mark, as another may have left since: what it leads to is.
func without(old rawMessage, f slack.File) (string, obj, error) {
	props := sameProps(old)
	content := old.Content
	switch old.MessageType {
	case "RichText/Html", "RichText":
	case "Text": // it is sent again as HTML
		content = strings.ReplaceAll(html.EscapeString(content), "\n", "<br>")
	default: // a kind of its own, which an edit would undo
		return "", nil, errNotHere
	}
	var list []json.RawMessage
	inner(old.Properties["files"], &list)
	for i, one := range list {
		raw, _ := json.Marshal([]json.RawMessage{one})
		if at := filesOf(rawMessage{ID: old.ID, Properties: map[string]json.RawMessage{"files": raw}}); len(at) == 1 && at[0].URLPrivate == f.URLPrivate && at[0].Name == f.Name {
			left, err := json.Marshal(slices.Delete(slices.Clone(list), i, i+1))
			props["files"] = string(left)
			return content, props, err
		}
	}
	if old.MessageType == "Text" {
		return "", nil, errNoSuchFile
	}
	var out strings.Builder
	found, clip, read := false, false, 0 // clip: in the one that leaves
	for z := html.NewTokenizer(strings.NewReader(old.Content)); ; {
		if z.Next() == html.ErrorToken {
			break
		}
		raw := string(z.Raw())
		read += len(raw)
		t := z.Token()
		if clip {
			clip = t.Type != html.EndTagToken || t.Data != "video"
			continue
		}
		if !found && (t.Data == "img" || t.Data == "video" && t.Type == html.StartTagToken) {
			for _, a := range t.Attr {
				src := a.Val
				if t.Data == "img" {
					src = pictureAt(src)
				}
				if a.Key == "src" && src != "" && slackID("F", old.ID+src) == f.ID {
					found, clip, raw = true, t.Data == "video" && strings.Contains(old.Content[read:], "</video"), ""
				}
			}
		}
		out.WriteString(raw)
	}
	if !found {
		return "", nil, errNoSuchFile
	}
	return strings.ReplaceAll(out.String(), "<p></p>", ""), props, nil
}

// asText is a property as it is written: JSON goes inside a string.
func asText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

// partsOf are the answers a message quotes, and the pictures in it that show
// as files.
func partsOf(m rawMessage) (quotes, pictures []*html.Node) {
	if m.MessageType == "Text" {
		return nil, nil
	}
	root, err := html.Parse(strings.NewReader(m.Content))
	if err != nil {
		return nil, nil
	}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		kind := attr(n, "itemtype")
		switch {
		case n.Type == html.TextNode:
		case n.Data == "blockquote":
			if kind == replyType {
				quotes = append(quotes, n)
			}
			return
		case n.Data == "img" && kind != emojiType && kind != orgEmojiType && (strings.Contains(kind, "AMS") || pictureAt(attr(n, "src")) != ""):
			pictures = append(pictures, n)
		case n.Data == "video":
			pictures = append(pictures, n)
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return quotes, pictures
}

func outer(n *html.Node) string {
	var b strings.Builder
	_ = html.Render(&b, n)
	return b.String()
}

func squeezed(s string) string { return strings.Join(strings.Fields(s), "") }

// said is a node's text with its emoji.
func said(n *html.Node) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	out := ""
	if n.Data == "img" || n.Data == "emoji" {
		out = attr(n, "alt")
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		out += said(c)
	}
	return out
}

func bodyOf(content string) *html.Node {
	root, err := html.Parse(strings.NewReader(content))
	if err != nil {
		return nil
	}
	for n := root.FirstChild; n != nil; n = n.NextSibling {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Data == "body" {
				return c
			}
		}
	}
	return nil
}

func inside(n *html.Node) string {
	out := ""
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		out += outer(c)
	}
	return out
}

// swapQuote puts q back where content has only its words.
func swapQuote(content string, q *html.Node) (string, bool) {
	body := bodyOf(content)
	if body == nil {
		return content, false
	}
	shown := &blockWriter{}
	shown.quote(q)
	want := ""
	for _, e := range shown.cur {
		if o, ok := e.(obj); ok {
			text, _ := o["text"].(string)
			want += text
		}
	}
	for c := body.FirstChild; c != nil; c = c.NextSibling {
		if c.Data == "blockquote" && attr(c, "itemtype") != replyType && squeezed(said(c)) == squeezed(want) {
			before, after := "", ""
			for p := body.FirstChild; p != c; p = p.NextSibling {
				before += outer(p)
			}
			for p := c.NextSibling; p != nil; p = p.NextSibling {
				after += outer(p)
			}
			return before + outer(q) + after, true
		}
	}
	return content, false
}

// titled takes the title off the first line of content. A first line that
// isn't the title, nor all bold, means there is no title any more.
func titled(content, subject string) (title, rest string) {
	body := bodyOf(content)
	if body == nil || body.FirstChild == nil || body.FirstChild.Data != "p" {
		return "", content
	}
	p := body.FirstChild
	bold := true
	var line []*html.Node
	n := p.FirstChild
	for ; n != nil && n.Data != "br"; n = n.NextSibling {
		line = append(line, n)
		if n.Data != "strong" && n.Data != "b" && strings.TrimSpace(said(n)) != "" {
			bold = false
		}
		if n.FirstChild != nil && hasBreak(n) { // the bold goes past the line
			bold = false
		}
	}
	for _, l := range line {
		title += said(l)
	}
	title = strings.TrimSpace(title)
	if title == "" || !bold && squeezed(title) != squeezed(subject) {
		return "", content
	}
	for _, l := range line {
		p.RemoveChild(l)
	}
	if n != nil {
		p.RemoveChild(n)
	}
	if p.FirstChild == nil {
		body.RemoveChild(p)
	}
	return title, inside(body)
}

func hasBreak(n *html.Node) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Data == "br" || hasBreak(c) {
			return true
		}
	}
	return false
}
