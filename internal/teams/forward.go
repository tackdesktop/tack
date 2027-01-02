package teams

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"

	"github.com/some-du6e/clack/internal/slack"
)

// A message that forwards others has each one's text in a quote of this kind,
// one after the other at its end, and where it came from in a property: the
// first's has this name, the others' a number after it.
const (
	forwardStart   = `<blockquote itemtype="http://schema.skype.com/Forward"`
	forwardContext = "originalMessageContext"
	mostForwards   = 100
)

// forward is a message that another one forwards.
type forward struct {
	Sender  string          `json:"originalSender"`
	Sent    json.RawMessage `json:"originalSentTime"`
	ID      json.RawMessage `json:"messageId"`
	Parent  json.RawMessage `json:"parentMessageId"`
	Conv    string          `json:"originalThreadId"`
	Subject string          `json:"subject"`
	Cards   json.RawMessage `json:"cards"`
	Files   json.RawMessage `json:"files"`

	content string
	raw     string // with the quote's own tags
}

// forwards takes the messages that m forwards out of its content: rest is what
// whoever sent it wrote. What doesn't say where it came from stays as a quote.
func (m rawMessage) forwards() (rest string, out []forward) {
	rest = m.Content
	if m.MessageType == "Text" || !strings.Contains(rest, forwardStart) {
		return rest, nil
	}
	var kept strings.Builder
	for i := range mostForwards {
		name := forwardContext
		if i > 0 {
			name += strconv.Itoa(i)
		}
		at := strings.Index(rest, forwardStart)
		if at < 0 || len(m.Properties[name]) == 0 {
			break
		}
		size, inside := quoteAt(rest[at:])
		f := forward{content: inside, raw: rest[at : at+size]}
		inner(m.Properties[name], &f)
		if size == 0 || f.Sender == "" {
			break
		}
		kept.WriteString(rest[:at])
		rest = rest[at+size:]
		out = append(out, f)
	}
	return kept.String() + rest, out
}

// quoteAt is the quote s starts with, and those inside it: its length, and what
// is between its tags.
func quoteAt(s string) (size int, inside string) {
	depth, from := 0, 0
	z := html.NewTokenizer(strings.NewReader(s))
	for {
		kind := z.Next()
		if kind == html.ErrorToken {
			return 0, ""
		}
		was := size
		size += len(z.Raw())
		if name, _ := z.TagName(); string(name) != "blockquote" {
			continue
		}
		switch kind {
		case html.StartTagToken:
			if depth++; depth == 1 {
				from = size
			}
		case html.EndTagToken:
			if depth--; depth == 0 {
				return size, s[from:was]
			}
		}
	}
}

// ownLink is this app's link to a message, in the text of one.
func (b *Bridge) ownLink() *regexp.Regexp {
	return regexp.MustCompile(`(?:<a [^>]*href="|&lt;)?https://` + regexp.QuoteMeta(b.tenant.Domain) + `\.slack\.com/archives/([A-Z0-9]+)/p([0-9]{10})([0-9]{6})[^"<\s]*(?:"[^>]*>.*?</a>)?`)
}

var (
	// what may follow the link that a message ends with
	onlyEnds = regexp.MustCompile(`^(?:\s|&nbsp;|<br ?/?>|</[a-z]+>)*$`)
	noLine   = regexp.MustCompile(`(?:<br ?/?>|\s)+((?:</[a-z]+>\s*)*)$|<(?:p|div)>\s*</(?:p|div)>`)
)

// forwardOf is the message that content ends with a link to, as Slack's Forward
// writes it, and note the rest of it: Teams can send that one itself, with all
// that it has. ok is false for what has to go as a text: a link in the middle of
// one, several of them, or to what isn't a message in Teams.
func (b *Bridge) forwardOf(content string) (conv, id, note string, ok bool) {
	at := b.ownLink().FindAllStringSubmatchIndex(content, 2)
	if len(at) != 1 || !onlyEnds.MatchString(content[at[0][1]:]) {
		return "", "", "", false
	}
	ch, ts := content[at[0][2]:at[0][3]], content[at[0][4]:at[0][5]]+"."+content[at[0][6]:at[0][7]]
	conv, ok = b.convOf(ch)
	if m, known := b.sess.World.Message(ch, ts); !ok || !known || ch == agentConv || ch == calConv || b.isHuddleRow(ch, ts) || m.Subtype != "" && m.Subtype != "bot_message" && m.Subtype != "thread_broadcast" {
		return "", "", "", false
	}
	note = content[:at[0][0]] + content[at[0][1]:]
	if said(bodyOf(note)) == "" {
		note = ""
	}
	return conv, teamsID(ts), noLine.ReplaceAllString(note, "$1"), true
}

// forward has Teams send a message of from's to conv's people, with note, and
// returns the new one's id.
func (r *Remote) forward(ctx context.Context, from, id, conv, note, name string, mentions []Mention, try string) (string, error) {
	if try == "" { // it is looked for by this name
		try = "tack-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	msg, err := newMessage(ctx, note, name, mentions, "", try)
	if err != nil {
		return "", err
	}
	var res json.RawMessage
	err = r.do(ctx, "encaminhar", "POST", audIC3, r.conversation(from, "")+"/messages/forward",
		obj{"targetThreadIds": []string{conv}, "messageIds": []string{id}, "additionalMessage": msg, "templateId": "basic_forward_message_template"}, &res)
	if err != nil {
		return "", err
	}
	switch status, made := forwardAnswer(res); {
	case status >= 300:
		return "", statusError{"encaminhar", status}
	case made != 0:
		return strconv.FormatInt(made, 10), nil
	}
	// it took it, and doesn't say which one it made
	for _, d := range []time.Duration{0, time.Second, 3 * time.Second} {
		if !wait(ctx, d) {
			break
		}
		if made, err := r.arrived(ctx, conv, "", try, time.Time{}); err == nil && made != "" {
			return made, nil
		}
	}
	return "", errors.New("teams: o encaminhamento não devolveu a mensagem")
}

// forwardAnswer reads what Teams says of a forward: a list with one for each
// conversation, or that one alone. What it says otherwise is no refusal: 0, 0.
func forwardAnswer(raw json.RawMessage) (status int, made int64) {
	type one struct {
		Status flexInt `json:"statusCode"`
		ID     flexInt `json:"messageId"`
	}
	var list []one
	if json.Unmarshal(raw, &list) != nil {
		list = make([]one, 1)
		_ = json.Unmarshal(raw, &list[0])
	}
	if len(list) == 0 {
		return 0, 0
	}
	return int(list[0].Status), int64(list[0].ID)
}

func unquoted(raw json.RawMessage) string {
	if s := strings.Trim(string(raw), `"`); s != "null" {
		return s
	}
	return ""
}

// shared is a forwarded message as Slack's card for a shared one: who wrote it,
// what it says, its files and cards, and where it is. i is its place in m.
func (b *Bridge) shared(m Message, f forward, i int) slack.Attachment {
	author := b.userID(f.Sender)
	u, known := b.person(author)
	if !known && (strings.HasPrefix(f.Sender, "8:") || strings.HasPrefix(f.Sender, "28:")) && b.remote != nil && b.sess != nil { // at the start tenant asks
		b.mu.Lock()
		asked := b.asked[f.Sender]
		b.asked[f.Sender] = true
		b.mu.Unlock()
		if !asked {
			go b.introduce([]string{f.Sender}) // the card has the name once it is known
		}
	}
	if u.Name == "" {
		u.Name = unknownName
	}
	content := f.content
	if f.Subject != "" {
		content = "<p><b>" + html.EscapeString(f.Subject) + "</b></p>" + content
	}
	id := unquoted(f.ID)
	a := slack.Attachment{IsShare: true, IsMsgUnfurl: true, AuthorID: author, AuthorName: u.Name}
	var blocks json.RawMessage
	named := b.mentions(m.Properties.Mentions, f.Conv)
	a.Text, blocks = toSlackWith(content, func(item int, name string) string {
		if !mentionsNamed(m.Properties.Mentions, item, name) { // the numbers are the first message's
			return ""
		}
		return named(item, name)
	}, b.orgEmojiNamed)
	if a.Fallback = a.Text; blocks != nil {
		_ = json.Unmarshal([]byte(`[{"message":{"blocks":`+string(blocks)+`}}]`), &a.MessageBlocks)
	}
	ts, err := slackTS(id)
	if t, terr := time.Parse(time.RFC3339, unquoted(f.Sent)); err != nil && terr == nil {
		ts, err = slackTS(strconv.FormatInt(t.UnixMilli(), 10))
	}
	if err == nil {
		a.TS, _ = json.Marshal(ts)
	}
	ch, here := b.idOf(f.Conv)
	if here && err == nil && id != "" {
		a.ChannelID = ch
		a.FromURL = "https://" + b.tenant.Domain + ".slack.com/archives/" + ch + "/p" + strings.Replace(ts, ".", "", 1)
		if root := unquoted(f.Parent); root != "" && root != "0" && root != id && strings.HasPrefix(ch, "C") {
			if rts, err := slackTS(root); err == nil {
				a.FromURL += "?thread_ts=" + rts + "&cid=" + ch
				a.IsReplyUnfurl = true
			}
		}
	} else {
		a.ChannelID = slackID("G", "elsewhere:"+f.Conv) // one that isn't the viewer's: the card says only that
	}
	raw := rawMessage{ID: m.ID + "." + strconv.Itoa(i), From: f.Sender, ConversationLink: m.ConversationLink, MessageType: "RichText/Html",
		Properties: map[string]json.RawMessage{"files": f.Files, "cards": f.Cards}}
	to, _ := b.idOf(convIn(m.ConversationLink))
	at, _ := slackTS(m.ID)
	a.Files = b.withTexts(append(b.pictures(raw.ID, content), b.inline(to, at, filesOf(raw))...))
	cards, _, pics := cardsAndActs(raw)
	for k := range cards {
		cards[k].Blocks = withoutAsks(cards[k].Blocks)
	}
	b.cardPictures(cards, pics)
	a.Children = cards
	return a
}

// withoutAsks leaves out of a card the buttons only the app behind it answers:
// it knows nothing of this copy.
func withoutAsks(blocks json.RawMessage) json.RawMessage {
	var all, out []obj
	if json.Unmarshal(blocks, &all) != nil {
		return blocks
	}
	for _, one := range all {
		switch one["type"] {
		case "input":
			continue
		case "actions":
			els, _ := one["elements"].([]any)
			var links []any
			for _, e := range els {
				if o, _ := e.(map[string]any); o["url"] != nil {
					links = append(links, e)
				}
			}
			if len(links) == 0 {
				continue
			}
			one["elements"] = links
		}
		out = append(out, one)
	}
	if len(out) == 0 {
		return nil
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return blocks
	}
	return raw
}

func mentionsNamed(raw string, item int, name string) bool {
	var ms []Mention
	_ = json.Unmarshal([]byte(raw), &ms)
	for _, m := range ms {
		if m.ItemID == item && m.DisplayName != "" && strings.TrimPrefix(name, "@") == m.DisplayName {
			return true
		}
	}
	return false
}

// forwardProps are the properties a message's forwards are in.
func forwardProps(m rawMessage) obj {
	props := obj{}
	for k, raw := range m.Properties {
		if (strings.HasPrefix(k, forwardContext) || k == "forwardTemplateId" || k == "additionalMessageContext") && len(raw) > 0 && string(raw) != "null" {
			props[k] = asText(raw)
		}
	}
	return props
}
