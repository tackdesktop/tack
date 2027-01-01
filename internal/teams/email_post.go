package teams

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"github.com/some-du6e/clack/internal/slack"
)

// An email sent to a channel's address is a post there: its body is the post's,
// its subject the title, and who it is from and to are in a property.
type emailUser struct {
	Name string `json:"name"`
	Addr string `json:"smtp"`
}

func mailNames(list ...emailUser) (out slack.EmailAddresses) {
	for _, u := range list {
		if u.Name = strings.TrimSpace(u.Name); u.Name != "" || u.Addr != "" {
			out = append(out, slack.EmailAddress{Name: u.Name, Address: strings.TrimSpace(u.Addr)})
		}
	}
	return out
}

// email is m's email as Slack has one, a file with the message in it. rest is
// what stays in the message: the pictures that came in the email. Those of other
// sites, which tell the sender who read it, are left out. ok is false when m is no email, or
// doesn't say who sent it.
func (m rawMessage) email() (file slack.File, rest string, ok bool) {
	var v struct {
		From, Sender emailUser
		To, Cc       []emailUser
		Link         string `json:"emailLink"`
	}
	inner(m.Properties["emaildetails"], &v)
	from := mailNames(v.From)
	if len(from) == 0 {
		from = mailNames(v.Sender)
	}
	if len(from) == 0 {
		return file, "", false
	}
	subject := ""
	_ = json.Unmarshal(m.Properties["subject"], &subject)
	body := bodyOf(m.Content)
	if body == nil {
		return file, "", false
	}
	take := func(names ...string) {
		var gone []*html.Node
		for n := range body.Descendants() {
			if n.Type == html.ElementNode && slices.Contains(names, n.Data) {
				gone = append(gone, n)
			}
		}
		for _, n := range gone {
			if n.Data == "img" && allowedMedia(attr(n, "src")) {
				rest += outer(n)
			}
			n.Parent.RemoveChild(n)
		}
	}
	take("img", "script", "link", "video", "iframe")
	page := inside(body)
	take("style")
	words := written(body)
	name := strings.TrimSpace(subject)
	if name == "" {
		name = say("(No subject)", "(Sem assunto)")
	}
	file = slack.File{ID: slackID("F", m.ID+"email"), Name: name, Title: name, Subject: name, Mode: "email", Filetype: "email", PrettyType: say("Email", "E-mail"), Mimetype: "text/html",
		From: from, To: mailNames(v.To...), Cc: mailNames(v.Cc...), SimplifiedHTML: page, PlainText: words, PreviewPlainText: clip(words, 500)}
	if ms, err := strconv.ParseInt(m.ID, 10, 64); err == nil {
		file.Timestamp, file.Created = ms/1000, ms/1000
	}
	if safeURL(v.Link) {
		file.URLPrivate, file.Permalink = v.Link, v.Link
	}
	return file, rest, true
}

var (
	spaced = regexp.MustCompile(`[ \t]*\n[ \t]*`)
	gaps   = regexp.MustCompile(`\n{3,}`)
)

// written is a page's text, its lines and paragraphs apart as they are there.
func written(n *html.Node) string {
	var b strings.Builder
	var walk func(n *html.Node, pre bool)
	walk = func(n *html.Node, pre bool) {
		around := ""
		switch n.Data {
		case "br":
			b.WriteByte('\n')
		case "p", "h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "ul", "ol", "table", "hr":
			around = "\n\n"
		case "div", "li", "tr", "pre", "section", "article", "header", "footer":
			around = "\n"
		case "td", "th":
			around = " "
		}
		if n.Type == html.TextNode {
			if pre {
				b.WriteString(n.Data)
			} else {
				b.WriteString(spaces.ReplaceAllString(n.Data, " "))
			}
			return
		}
		b.WriteString(around)
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, pre || n.Data == "pre")
		}
		b.WriteString(around)
	}
	walk(n, false)
	s := strings.ReplaceAll(b.String(), "\u00a0", " ")
	return strings.TrimSpace(gaps.ReplaceAllString(spaced.ReplaceAllString(s, "\n"), "\n\n"))
}

// knowSenders says which of an email's people are members.
func (b *Bridge) knowSenders(f *slack.File) {
	b.umu.RLock()
	defer b.umu.RUnlock()
	for _, list := range []slack.EmailAddresses{f.From, f.To, f.Cc} {
		for i := range list {
			a := &list[i]
			if a.Address == "" || a.SlackUserID != "" {
				continue
			}
			for id, u := range b.users {
				if strings.EqualFold(u.Email, a.Address) {
					a.SlackUserID = id
					break
				}
			}
		}
	}
}
