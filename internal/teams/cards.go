package teams

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/net/html"

	"github.com/some-du6e/clack/internal/emoji"
	"github.com/some-du6e/clack/internal/slack"
)

// cards are a message's app cards as Slack attachments: the coloured bar,
// the title, the text and the facts that alarms and pipelines post.
func cards(m rawMessage) []slack.Attachment {
	as, _, _ := cardsAndActs(m)
	return as
}

// cardsAndActs are the cards, what their buttons do, and where their pictures
// are, by the key that follows cardPic.
func cardsAndActs(m rawMessage) ([]slack.Attachment, map[string]cardAct, map[string]string) {
	from := cardAct{Conv: convIn(m.ConversationLink), Msg: m.ID}
	if _, root, ok := strings.Cut(m.ConversationLink, ";messageid="); ok {
		from.Root = root
	} else if strings.HasSuffix(from.Conv, "@thread.tacv2") {
		from.Root = m.ID
	}
	if g := botGUID.FindStringSubmatch(mriOf(m.From)); g != nil && from.Conv != "" {
		from.Bot = strings.ToLower(g[1])
	}
	acts, pics := map[string]cardAct{}, map[string]string{}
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
		if body = cardBody(c.Content); body == nil {
			continue
		}
		w := cardWriter{from: from, acts: acts, pics: pics}
		switch {
		case strings.EqualFold(c.ContentType, audioCard), c.ContentType == bannerCard: // in the message itself
			continue
		case c.ContentType == snippetCard:
			w.snippet(body)
		case strings.EqualFold(c.ContentType, loopCard):
			if at := str(body, "componentUrl"); !strings.Contains(m.Content, html.EscapeString(at)) {
				w.link(say("Open the Loop component", "Abrir o componente do Loop"), at)
			}
		case strings.Contains(c.ContentType, "o365connector"), body["@type"] == "MessageCard", body["sections"] != nil:
			w.connector(body)
		case strings.Contains(c.ContentType, "adaptive"), body["type"] == "AdaptiveCard":
			w.adaptive(body)
		default: // hero, thumbnail and the like
			w.title(str(body, "title"))
			w.say(str(body, "subtitle"))
			w.say(str(body, "text"))
			for _, x := range items(body["images"]) {
				w.picture(str(x, "url"), str(x, "alt"), strings.Contains(c.ContentType, "thumbnail"))
			}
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
	return out, acts, pics
}

const (
	bannerCard  = "application/vnd.microsoft.teams.messaging-announcementBanner"
	snippetCard = "application/vnd.microsoft.card.codesnippet"
	loopCard    = "application/vnd.microsoft.card.fluidEmbedCard"
)

// snippet is a piece of code of the former Teams, which has it elsewhere: what
// it is, and where it can be read.
func (w *cardWriter) snippet(c map[string]any) {
	about := []string{say("Code snippet", "Trecho de código")}
	if l := str(c, "language"); l != "" {
		about = append(about, l)
	}
	if n, err := strconv.Atoi(fmt.Sprint(c["lines"])); err == nil && n == 1 {
		about = append(about, say("1 line", "1 linha"))
	} else if n > 1 {
		about = append(about, fmt.Sprintf(say("%d lines", "%d linhas"), n))
	}
	w.title(or(str(c, "name"), about[0]))
	w.say(strings.Join(about, " · "))
	w.buttons = append(w.buttons, obj{"type": "button", "action_id": openCard, "value": openCard, "text": obj{"type": "plain_text", "text": say("Open in Teams", "Abrir no Teams"), "emoji": true}})
}

// banner is an announcement's in a channel: its title, and its picture as a card
// that is only that, when it has one. ok is false for any other message.
func (m rawMessage) banner(pics map[string]string) (title string, picture slack.Attachment, ok bool) {
	var list []struct {
		ContentType string          `json:"contentType"`
		Content     json.RawMessage `json:"content"`
	}
	inner(m.Properties["cards"], &list)
	for _, c := range list {
		if c.ContentType != bannerCard {
			continue
		}
		type image struct {
			Src    string  `json:"src"`
			Alt    string  `json:"imageAltText"`
			Width  flexInt `json:"imageWidth"`
			Height flexInt `json:"imageHeight"`
		}
		var v struct {
			Images struct {
				Whole image `json:"origImage"`
				Shown image `json:"croppedImage"`
			} `json:"imageData"`
		}
		inner(c.Content, &v)
		_ = json.Unmarshal(m.Properties["title"], &title)
		i := v.Images.Shown
		if i.Src == "" {
			i = v.Images.Whole
		}
		if at := pictureAt(i.Src); at != "" {
			k := slackID("", at)
			pics[k] = at
			picture = slack.Attachment{Fallback: or(i.Alt, say("Picture of the announcement", "Imagem do comunicado")), ImageURL: cardPic + k, ImageWidth: int(i.Width), ImageHeight: int(i.Height)}
		}
		return strings.TrimSpace(title), picture, true
	}
	return "", picture, false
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
	asks    []cardAct // buttons the app behind the card answers; those with no Bot only in Teams
	styles  []string  // the asks', as the card says
	inputs  []map[string]any
	from    cardAct            // whose card it is
	pics    map[string]string  // where its pictures are; nil drops them
	beside  obj                // a small picture, for the next section
	acts    map[string]cardAct // what the buttons do, for all the message's cards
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
		b := obj{"type": "section", "text": mrkdwnObj(part)}
		if w.beside != nil {
			b["accessory"], w.beside = w.beside, nil
		}
		w.blocks = append(w.blocks, b)
	}
}

// picture shows one of the card's: a small one beside the text that follows,
// as Slack's apps have them.
func (w *cardWriter) picture(src, alt string, small bool) {
	at := pictureAt(src)
	if at == "" || w.pics == nil {
		return
	}
	k := slackID("", at)
	w.pics[k] = at
	if alt = strings.TrimSpace(alt); alt == "" {
		alt = say("image", "imagem")
	}
	img := obj{"type": "image", "image_url": cardPic + k, "alt_text": clip(alt, 1900)}
	if small {
		w.pictureAlone()
		w.beside = img
		return
	}
	w.blocks = append(w.blocks, img)
}

// pictureAlone puts a small picture no text came after.
func (w *cardWriter) pictureAlone() {
	if w.beside != nil {
		w.blocks = append(w.blocks, obj{"type": "context", "elements": []any{w.beside}})
		w.beside = nil
	}
}

// smallPicture tells an icon or a face from a picture to look at.
func smallPicture(o map[string]any, size string) bool {
	switch strings.ToLower(size) {
	case "small", "medium":
		return true
	}
	if strings.EqualFold(str(o, "style"), "person") {
		return true
	}
	px, err := strconv.Atoi(strings.TrimSuffix(or(str(o, "width"), str(o, "height")), "px"))
	return err == nil && px > 0 && px <= 100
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

// opens is a button that shows another part of the card. With one button in
// it, as they mostly have, it is a form here.
func (w *cardWriter) opens(x map[string]any) {
	card, _ := x["card"].(map[string]any)
	in := cardWriter{from: w.from, acts: w.acts, pics: w.pics}
	in.adaptive(card)
	in.pictureAlone()
	if len(in.asks) != 1 || in.asks[0].Bot == "" || len(in.buttons) > 0 || !in.canAsk() || str(x, "title") == "" {
		w.submit(map[string]any{"title": x["title"], "data": "card"})
		return
	}
	a := in.asks[0]
	a.Send, a.Title, a.Intro = a.Title, str(x, "title"), in.blocks
	if !a.Alone {
		a.Form = in.inputs
	}
	w.asks, w.styles = append(w.asks, a), append(w.styles, str(x, "style"))
}

// canAsk: every input can be shown in a form here.
func (w *cardWriter) canAsk() bool {
	for _, in := range w.inputs {
		n := len(items(in["choices"]))
		if str(in, "type") == "Input.ChoiceSet" && (n == 0 || n > 100) {
			return false
		}
	}
	return true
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
func (w *cardWriter) submit(x map[string]any) {
	a, ok := actOf(x)
	if ok {
		a.Conv, a.Msg, a.Root, a.Bot = w.from.Conv, w.from.Msg, w.from.Root, w.from.Bot
		a.Alone = strings.EqualFold(str(x, "associatedInputs"), "none")
	}
	if a.Title != "" {
		w.asks = append(w.asks, a)
		w.styles = append(w.styles, str(x, "style"))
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
	w.pictureAlone()
	if len(w.links) > 0 {
		w.lines = append(w.lines, strings.Join(w.links, "  •  "))
	}
	a.Text = strings.Join(w.lines, "\n")
	var there []string
	for i, act := range w.asks {
		if act.Bot == "" || w.acts == nil || !w.canAsk() {
			there = append(there, act.Title)
			continue
		}
		if !act.Alone {
			act.Form = append(slices.Clone(w.inputs), act.Form...)
		}
		k := act.key()
		w.acts[k] = act
		el := obj{"type": "button", "action_id": doCard + strconv.Itoa(i), "value": k, "text": obj{"type": "plain_text", "text": named(clip(act.Title, 60)), "emoji": true}}
		if s := map[string]string{"positive": "primary", "destructive": "danger"}[strings.ToLower(w.styles[i])]; s != "" {
			el["style"] = s
		}
		w.buttons = append(w.buttons, el)
	}
	if len(there) > 0 {
		w.block("context", say("In Teams: ", "No Teams: ")+escape(strings.Join(there, "  ·  ")))
		w.buttons = append(w.buttons, obj{"type": "button", "action_id": openCard, "value": openCard, "text": obj{"type": "plain_text", "text": say("Answer in Teams", "Responder no Teams"), "emoji": true}})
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
	a.Fallback = plainText(a.Fallback) // what a notification says
	return a, a.Title != "" || a.Text != "" || len(a.Fields) > 0 || len(w.blocks) > 0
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
				w.submit(map[string]any{"title": x["name"], "data": "connector"}) // only Teams can
				continue
			}
			w.link(str(x, "name"), str(ts[0], "uri"))
		}
	}
	for _, s := range items(c["sections"]) {
		w.picture(str(s, "activityImage"), "", true)
		for _, k := range []string{"title", "activityTitle", "activitySubtitle", "activityText", "text"} {
			w.say(str(s, k))
		}
		for _, f := range items(s["facts"]) {
			w.fact(str(f, "name"), str(f, "value"))
		}
		for _, x := range items(s["images"]) {
			w.picture(str(x, "image"), str(x, "title"), false)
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
	case "Input.Text", "Input.Number", "Input.Date", "Input.Time", "Input.Toggle", "Input.ChoiceSet":
		if str(o, "id") != "" {
			w.inputs = append(w.inputs, o)
		}
	case "Input.Rating":
		if str(o, "id") != "" {
			w.inputs = append(w.inputs, starChoices(o))
		}
	case "Rating":
		w.say(rating(o))
	case "Image":
		w.picture(str(o, "url"), str(o, "altText"), smallPicture(o, str(o, "size")))
	case "ImageSet":
		for _, x := range items(o["images"]) {
			w.picture(str(x, "url"), str(x, "altText"), smallPicture(x, or(str(x, "size"), str(o, "imageSize"), "medium")))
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
		case "Action.Submit", "Action.Execute":
			w.submit(x)
		case "Action.ShowCard": // a part that opens
			w.opens(x)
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
	if link := b.linkTo(ch, ts); link != "" && b.OpenCall != nil {
		b.OpenCall(link)
	}
}

// linkTo is a message's address in Teams.
func (b *Bridge) linkTo(ch, ts string) string {
	conv, ok := b.convOf(ch)
	if !ok {
		return ""
	}
	id := teamsID(ts)
	link := "https://teams.microsoft.com/l/message/" + url.PathEscape(conv) + "/" + id
	if m, ok := b.sess.World.Message(ch, ts); ok && m.ThreadTS != "" && m.ThreadTS != ts {
		link += "?parentMessageId=" + teamsID(m.ThreadTS)
	}
	return link
}
