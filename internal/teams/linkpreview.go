package teams

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/slack"
	"golang.org/x/net/html"
)

// In Teams a link's preview goes with the message, made by who sends it: its
// service reads the page, so that the site never sees the sender. One goes, as
// Teams shows one.

const hyperLink = "http://schema.skype.com/HyperLink"

// linkPreview is what the service says of a page.
type linkPreview struct {
	URL         string `json:"url"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Picture     string `json:"thumbnail"`
	Size        *struct {
		W flexInt `json:"width"`
		H flexInt `json:"height"`
	} `json:"thumbnail_meta"`
}

// linkSlot is a link asked about, once.
type linkSlot struct {
	at   time.Time
	done chan struct{}
	page linkPreview // once done; without a title, there is none

	trouble bool // it failed, and not over the page; under Bridge.mu
}

const (
	linkFor  = 10 * time.Minute
	linkMost = 200
	linkWait = 1500 * time.Millisecond // a message waits no longer for its link's preview
)

var infoPath = regexp.MustCompile(`^/urlp/v1/url/info$`)

// infoAt is where the service tells of link.
func (r *Remote) infoAt(link string) string {
	host := "de-prod.asyncgw.teams.microsoft.com"
	if u, err := url.Parse(r.media); err == nil && strings.HasSuffix(u.Hostname(), ".asyncgw.teams.microsoft.com") {
		host = u.Hostname()
	}
	return "https://" + host + "/urlp/v1/url/info?url=" + url.QueryEscape(link)
}

func (r *Remote) pageAt(ctx context.Context, link string) (p linkPreview, err error) {
	raw, _, err := r.object(ctx, r.infoAt(link))
	if err != nil {
		return p, err
	}
	if json.Unmarshal(raw, &p) != nil {
		return linkPreview{}, errors.New("teams: a prévia do link não veio como se esperava")
	}
	p.URL = link // as it was written, not where it led
	p.Title, p.Description = clip(strings.TrimSpace(p.Title), 300), clip(strings.TrimSpace(p.Description), 1000)
	return p, nil
}

// siteName is a name with a dot whose last part isn't a number.
var siteName = regexp.MustCompile(`^[^{}]+\.[\pL][^.{}]*$`)

// previewed reports whether a site of its own is behind link: nothing is asked
// about addresses of this network, nor about Teams and its files, which show
// by themselves.
func previewed(link string) bool {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.User != nil || len(link) > 2000 {
		return false
	}
	h := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if _, err := netip.ParseAddr(h); err == nil || !siteName.MatchString(h) { // an address in numbers has other spellings
		return false
	}
	for _, own := range []string{".local", ".localhost", ".localdomain", ".internal", ".intranet", ".private", ".corp", ".home", ".lan", ".home.arpa", ".sharepoint.com", ".slack.com"} {
		if strings.HasSuffix(h, own) {
			return false
		}
	}
	return !teamsHost(h) && !mediaHost(h) && h != "teams.live.com"
}

// firstLink is the link of a message that has a preview: the first, out of what it
// quotes and of code. "" is none.
func firstLink(content string) (link string) {
	if !strings.Contains(content, "href=") {
		return ""
	}
	root, err := html.Parse(strings.NewReader(content))
	if err != nil {
		return ""
	}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		switch n.Data {
		case "blockquote", "pre", "code":
			if n.Type == html.ElementNode {
				return
			}
		case "a":
			if u := attr(n, "href"); previewed(u) {
				link = u
				return
			}
		}
		for c := n.FirstChild; c != nil && link == ""; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return link
}

// look asks about link, unless it was lately. What had trouble is asked again when
// a message goes, not each time its draft is saved.
func (b *Bridge) look(link string, goes bool) *linkSlot {
	now := time.Now()
	b.mu.Lock()
	defer b.mu.Unlock()
	if s := b.looked[link]; s != nil && now.Sub(s.at) < linkFor && !(s.trouble && goes) {
		return s
	}
	if b.looked == nil || len(b.looked) >= linkMost {
		b.looked = map[string]*linkSlot{}
	}
	s := &linkSlot{at: now, done: make(chan struct{})}
	b.looked[link] = s
	go func() {
		defer close(s.done)
		ctx, cancel := context.WithTimeout(b.ctx, 15*time.Second)
		defer cancel()
		page, err := b.remote.pageAt(ctx, link)
		if err != nil {
			log.Printf("teams: prévia de link: %v", err)
			b.mu.Lock()
			s.trouble = !slices.ContainsFunc([]int{400, 403, 404, 415, 422}, func(status int) bool { return isStatus(err, status) })
			b.mu.Unlock()
			return
		}
		s.page = page
	}()
	return s
}

// linkTyped is for how long a link at the end of what is being written stays the
// same before it is asked about: it may be only the start of one.
const linkTyped = 3 * time.Second

// Drafted is told of a message being written: its link's preview is at hand when
// it goes.
func (b *Bridge) Drafted(blocks json.RawMessage) {
	if b.remote == nil || !b.remote.write {
		return
	}
	content, link := "", ""
	if strings.Contains(string(blocks), "http") {
		content, _ = toTeams(blocks, "", b.who, b.emojiHTML)
		link = firstLink(content)
	}
	b.mu.Lock()
	b.writingLink = link
	b.mu.Unlock()
	switch {
	case link == "":
	case lastSaid(content) != link:
		b.look(link, false)
	default:
		time.AfterFunc(linkTyped, func() {
			b.mu.Lock()
			same := b.writingLink == link
			b.mu.Unlock()
			if same && b.ctx.Err() == nil {
				b.look(link, false)
			}
		})
	}
}

// links is what goes with a message for its link to have a preview, "" for none.
func (b *Bridge) links(ctx context.Context, content string) string {
	link := firstLink(content)
	if link == "" {
		return ""
	}
	s := b.look(link, true)
	late := time.NewTimer(linkWait)
	defer late.Stop()
	select {
	case <-s.done:
	case <-late.C:
		return ""
	case <-ctx.Done():
		return ""
	}
	if s.page.Title == "" {
		return ""
	}
	preview := obj{"title": s.page.Title, "description": s.page.Description}
	if s.page.Picture != "" {
		preview["previewurl"] = s.page.Picture
		if z := s.page.Size; z != nil && z.W > 0 && z.H > 0 {
			preview["previewmeta"] = obj{"width": z.W, "height": z.H}
		}
	}
	raw, _ := json.Marshal([]obj{{"@type": hyperLink, "itemid": "0", "url": link, "previewenabled": true, "preview": preview}})
	return string(raw)
}

// linksAfter are a message's once it reads as content: the ones it had, while
// their links are there, and that of a link it didn't have.
func (b *Bridge) linksAfter(ctx context.Context, old rawMessage, content string) string {
	var had []json.RawMessage
	inner(old.Properties["links"], &had)
	kept := []json.RawMessage{}
	for _, raw := range had {
		var l struct {
			URL string `json:"url"`
		}
		if json.Unmarshal(raw, &l) == nil && l.URL != "" && links(content)[sameLink(l.URL)] {
			kept = append(kept, raw)
		}
	}
	if len(kept) > 0 {
		raw, _ := json.Marshal(kept)
		return string(raw)
	}
	if link := firstLink(content); link == "" || links(old.Content)[sameLink(link)] { // its preview was taken out, or there is none
		return ""
	}
	return b.links(ctx, content)
}

// lastSaid is the address of the link that content ends with; "" when it ends
// with something else.
func lastSaid(content string) string {
	root, err := html.Parse(strings.NewReader(content))
	if err != nil {
		return ""
	}
	last := ""
	var walk func(n *html.Node, link string)
	walk = func(n *html.Node, link string) {
		switch {
		case n.Type == html.TextNode && strings.TrimSpace(n.Data) != "", n.Data == "img":
			last = link
		case n.Data == "a":
			link = attr(n, "href")
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, link)
		}
	}
	walk(root, "")
	return last
}

// sameLink is a link as it is compared: Teams may have added the last slash.
func sameLink(s string) string { return strings.TrimSuffix(s, "/") }

// links are all those of a message.
func links(content string) map[string]bool {
	out := map[string]bool{}
	root, err := html.Parse(strings.NewReader(content))
	if err != nil {
		return out
	}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Data == "a" {
			out[sameLink(attr(n, "href"))] = true
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return out
}

// Unpreview takes the links' previews out of a message of the viewer's, which
// stays as it is.
func (b *Bridge) Unpreview(ch, ts string) error {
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
	if old.MessageType != "RichText/Html" {
		return logged(errNotHere)
	}
	props := sameProps(old)
	props["links"] = "[]"
	return logged(b.remote.edit(ctx, conv, teamsID(ts), old.Content, nil, props))
}

var _ demo.Linker = (*Bridge)(nil)

// bigPicture is how wide a page's picture is to show whole under its text; a
// smaller one, or one that isn't wide, goes beside it.
const bigPicture = 400

// previews are the link previews of a message. Their pictures, of other sites,
// come through Teams' service too (pictureAt), by the keys in pics.
func previews(m rawMessage, pics map[string]string) []slack.Attachment {
	var list []struct {
		URL     string `json:"url"`
		Enabled *bool  `json:"previewenabled"`
		Preview struct {
			Title       string          `json:"title"`
			Description string          `json:"description"`
			Picture     string          `json:"previewurl"`
			Size        json.RawMessage `json:"previewmeta"`
		} `json:"preview"`
	}
	inner(m.Properties["links"], &list)
	var out []slack.Attachment
	for _, l := range list {
		if l.Preview.Title == "" || !safeURL(l.URL) || l.Enabled != nil && !*l.Enabled {
			continue
		}
		site := l.URL
		if u, err := url.Parse(l.URL); err == nil {
			site = strings.TrimPrefix(u.Hostname(), "www.")
		}
		a := slack.Attachment{ID: 100 + len(out), Title: l.Preview.Title, TitleLink: l.URL, FromURL: l.URL, OriginalURL: l.URL, ServiceName: site,
			Text: escape(l.Preview.Description), Fallback: l.Preview.Title}
		if at := pictureAt(l.Preview.Picture); at != "" && pics != nil {
			k := slackID("", at)
			pics[k] = at
			var size struct {
				W flexInt `json:"width"`
				H flexInt `json:"height"`
			}
			_ = json.Unmarshal(l.Preview.Size, &size)
			if w, h := int(size.W), int(size.H); w >= bigPicture && w > h {
				a.ImageURL, a.ImageWidth, a.ImageHeight = cardPic+k, w, h
			} else {
				a.ThumbURL, a.ThumbWidth, a.ThumbHeight = cardPic+k, w, h
			}
		}
		out = append(out, a)
	}
	return out
}
