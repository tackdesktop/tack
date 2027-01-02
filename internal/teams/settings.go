package teams

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"html"
	"image"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/emoji"
	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/slack"
)

// The viewer's own settings in Teams: availability, status message, what is
// muted or left unread, and the people of a group chat.

var _ demo.Settings = (*Bridge)(nil)

var (
	mePath     = regexp.MustCompile(`^/ups/[a-z0-9-]+/v1/me/(forceavailability/|publishnote|workLocation/)$`)
	devicePath = regexp.MustCompile(`^/ups/[a-z0-9-]+/v1/me/(endpoints/|reportmyactivity/|endpoints/[0-9a-f-]{36})$`)
	threadPath = regexp.MustCompile(`^/api/chatsvc/[a-z0-9-]+/v1/threads/([^/]+)/(members|properties|members/8:[A-Za-z0-9:._-]+)$`)
)

// allowedSettings is the rule for these writes, on a host already checked.
func allowedSettings(method string, u *url.URL) bool {
	if mePath.MatchString(u.EscapedPath()) {
		return method == "PUT" && u.RawQuery == ""
	}
	if m := devicePath.FindStringSubmatch(u.EscapedPath()); m != nil {
		how := map[string]string{"endpoints/": "PUT", "reportmyactivity/": "POST"}[m[1]]
		return u.RawQuery == "" && method == cmp.Or(how, "DELETE")
	}
	m := threadPath.FindStringSubmatch(u.EscapedPath())
	if m == nil {
		return false
	}
	conv, err := url.PathUnescape(m[1])
	if err != nil || !strings.HasPrefix(conv, "19:") || strings.Contains(conv, "/") {
		return false
	}
	switch m[2] {
	case "members":
		return method == "PUT" && u.RawQuery == ""
	case "properties":
		return method == "PUT" && u.RawQuery == "name=topic"
	}
	return (method == "DELETE" || method == "PUT") && u.RawQuery == ""
}

// own is what the viewer chose here (Bridge.mu).
type own struct {
	Standing
	under  Standing          // what a pause covers, for when it ends
	focus  bool              // in the calendar's focus time
	chosen int               // how many times it was chosen here
	last   time.Time         // and when
	marks  map[string]string // conversation -> the unread mark last seen or written
}

// presence is one person's, as Teams tells it.
type presence struct {
	State, Note string
	Until       time.Time // the note's
	Noted       time.Time // when it was set
	Out         bool      // of office, by the calendar
	Back        time.Time // when that ends, once known (away.go)
	Reply       string    // what who writes to them is told meanwhile
	Quiet       bool      // nothing notifies them
	Focus       bool      // in the focus time of their calendar
	Own         Standing  // what the person chose
}

// expiry reads a time Teams sent; none, or one it can't read, is never.
func expiry(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil || t.Year() >= 9999 {
		return time.Time{}
	}
	return t
}

const teamsTime = "2006-01-02T15:04:05.000Z"

func (r *Remote) putMe(ctx context.Context, what, path string, body any) error {
	return r.ask(ctx, request{what: what, method: "PUT", aud: audUPS, url: r.ups + "/v1/me/" + path, body: body, headers: upsHeaders()}, nil)
}

func upsHeaders() obj {
	return obj{"x-ms-client-type": "web", "x-ms-client-version": "1415/1.0.0.2018090100", "x-ms-client-user-agent": "Teams-V2-Web"}
}

// Status writes the status message. Teams' has no emoji of its own: it goes
// in front of the text, and noteStatus takes it from there.
func (b *Bridge) Status(text, icon string, until time.Time) error {
	text = noteWith(text, icon)
	body := obj{"message": ""}
	if text != "" {
		end := "9999-12-31T23:59:59.999Z"
		if !until.IsZero() {
			end = until.UTC().Format(teamsTime)
		}
		body = obj{"message": html.EscapeString(text), "expiry": end}
	}
	ctx, cancel := b.writing()
	defer cancel()
	if err := logged(b.remote.putMe(ctx, "status", "publishnote", body)); err != nil {
		return err
	}
	b.setNote(b.tenant.Self, presence{Note: text, Until: until})
	return nil
}

func noteWith(text, icon string) string {
	if name := strings.Trim(icon, ":"); name != "" {
		return strings.TrimSpace(emojiText(name) + " " + text)
	}
	return text
}

// StatusSince reports whether the viewer set a status other than this after t, in
// any of Teams' apps.
func (b *Bridge) StatusSince(t time.Time, text, icon string) (bool, error) {
	ctx, cancel := b.writing()
	defer cancel()
	me := b.tenant.Self
	all, err := b.remote.presence(ctx, []string{me})
	if err != nil {
		return false, logged(err)
	}
	note := all[me].Note
	return note != "" && all[me].Noted.After(t) && note != strings.Join(strings.Fields(noteWith(text, icon)), " "), nil
}

// planned wakes Follow, which may sleep past what is to be done at a time, and keeps that.
func (b *Bridge) planned() {
	b.hurry()
	go b.save()
}

var tags = regexp.MustCompile(`<[^>]*>`)

// noteText is a status message as plain text.
func noteText(s string) string {
	return strings.Join(strings.Fields(html.UnescapeString(tags.ReplaceAllString(s, " "))), " ")
}

// noteStatus splits a status message into Slack's text and emoji.
func noteStatus(note string) (text, icon string) {
	rs := []rune(note)
	if len(rs) == 0 {
		return "", ""
	}
	if name, end, ok := emoji.MatchUnicode(rs, 0); ok {
		return strings.TrimSpace(string(rs[end:])), ":" + strings.Trim(name, ":") + ":"
	}
	return note, ":speech_balloon:"
}

func (b *Bridge) setNote(mri string, p presence) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if p.Note != "" && !p.Until.IsZero() && time.Until(p.Until) <= 0 {
		p.Note, p.Until = "", time.Time{}
	}
	if !p.Out && p.Note == "" {
		delete(b.notes, mri)
		return
	}
	if p.Out && p.Back.IsZero() {
		p.Back = b.backs[mri].at
	}
	b.notes[mri] = p
}

// statusNow is what there is to say of somebody now. In Slack a person has one status: who is
// out of office has that one until they are back, and what they wrote is with what they answer.
type statusNow struct {
	note  string
	until time.Time // when that ends; zero when nobody said
	out   bool
	reply string
}

func (p presence) at(now time.Time) statusNow {
	note, until := p.Note, p.Until
	if note != "" && !until.IsZero() && !now.Before(until) {
		note, until = "", time.Time{}
	}
	if !p.Out || !p.Back.IsZero() && !now.Before(p.Back) {
		return statusNow{note: note, until: until}
	}
	t := statusNow{out: true, until: p.Back, reply: p.Reply}
	if note != "" && !strings.Contains(p.Reply, note) {
		t.reply = strings.TrimSpace(note + "\n" + p.Reply)
	}
	return t
}

func (b *Bridge) statusOf(mri string) statusNow {
	b.mu.Lock()
	p := b.notes[mri]
	b.mu.Unlock()
	if mri == b.tenant.Self && p.Note != "" { // it is what they wrote, and can change
		p.Out = false
	}
	return p.at(time.Now())
}

// noteUntil is when what noteOf says ends; zero when nobody said.
func (b *Bridge) noteUntil(mri string) time.Time { return b.statusOf(mri).until }

// replyText is an automatic reply as text, a line for each of its own.
func replyText(s string) string {
	s = tags.ReplaceAllString(lineEnds.ReplaceAllString(s, "\n"), "")
	var out []string
	for _, l := range strings.Split(html.UnescapeString(s), "\n") {
		if l = strings.Join(strings.Fields(l), " "); l != "" || len(out) > 0 && out[len(out)-1] != "" {
			out = append(out, l)
		}
	}
	return clip(strings.TrimSpace(strings.Join(out, "\n")), 2000)
}

var lineEnds = regexp.MustCompile(`(?i)<br\s*/?>|</(?:p|div|li|h[1-6]|tr)>`)

// awayOf is whether somebody is out of office, and what they answer then. The viewer's
// own isn't told: the status dialog would take it for a status that was set here.
func (b *Bridge) awayOf(mri string) (out bool, reply string) {
	t := b.statusOf(mri)
	return t.out && mri != b.tenant.Self, t.reply
}

// noteOf is what somebody's status message says, in Slack's two parts.
func (b *Bridge) noteOf(mri string) (text, icon string) {
	t := b.statusOf(mri)
	if t.note != "" {
		return noteStatus(t.note)
	}
	if t.out { // an afternoon away as much as a holiday: Slack's own for a calendar's
		return tr("Fora do escritório"), ":no_entry:"
	}
	return "", ""
}

func (r *Remote) property(ctx context.Context, what, conv, name, value string) error {
	return r.do(ctx, what, "PUT", audIC3, r.conversation(conv, "")+"/properties?name="+name, obj{name: value}, nil)
}

// Notify is what of a conversation notifies, in Teams too. A chat there is
// only muted or not. A channel has levels and no mute: muted here is silent
// there, and its level comes back with the sound.
func (b *Bridge) Notify(ch, level string, muted, mutes bool) error {
	conv, ok := b.convOf(ch)
	if !ok || conv == notesID {
		return nil
	}
	if strings.HasPrefix(ch, "C") {
		return b.setLevel(ch, level, muted)
	}
	if !mutes {
		return nil
	}
	return b.mute(ch, conv, muted)
}

func (b *Bridge) mute(ch, conv string, on bool) error {
	ctx, cancel := b.writing()
	defer cancel()
	if err := logged(b.remote.property(ctx, "silenciar", conv, "alerts", strconv.FormatBool(!on))); err != nil {
		return err
	}
	b.mu.Lock()
	b.muted[ch] = on
	b.mu.Unlock()
	return nil
}

const bookmark = "consumptionHorizonBookmark"

// Unread leaves ch unread from the message ts on, on every device.
func (b *Bridge) Unread(ch, ts string) error {
	if onlyHere(ch) {
		return nil
	}
	conv, ok := b.convOf(ch)
	id, err := strconv.ParseInt(teamsID(ts), 10, 64)
	if !ok || err != nil {
		return logged(errNotHere)
	}
	mark := strconv.FormatInt(id-1, 10) + ";" + strconv.FormatInt(time.Now().UnixMilli(), 10) + ";" + strconv.FormatInt(id, 10)
	defer b.telling(ch)()
	ctx, cancel := b.writing()
	defer cancel()
	if err := logged(b.remote.property(ctx, "não lida", conv, bookmark, mark)); err != nil {
		return err
	}
	b.mu.Lock()
	b.own.marks[ch] = mark
	b.readTo[ch] = strconv.FormatInt(id-1, 10)
	b.mu.Unlock()
	return nil
}

// group is a group chat's Teams id: what can be left, renamed and joined.
func (b *Bridge) group(ch string) (string, error) {
	conv, ok := b.convOf(ch)
	if !ok || !strings.HasPrefix(ch, "G") {
		return "", logged(errNotHere)
	}
	return conv, nil
}

func (r *Remote) thread(ctx context.Context, what, method, conv, rest string, body any) error {
	return r.do(ctx, what, method, audIC3, r.chat+"/v1/threads/"+url.PathEscape(conv)+rest, body, nil)
}

func (b *Bridge) Leave(ch string) error {
	if err := b.drop(ch, b.tenant.Self, "sair do grupo"); err != nil {
		return err
	}
	b.regroup(ch, nil, demo.SelfID)
	if conv, ok := b.convOf(ch); ok {
		b.leftChat(conv) // whether or not Teams says so to who is out of it
	}
	return nil
}

func (b *Bridge) Kick(ch, user string) error {
	defer b.forgetRolls()
	u, ok := b.person(user)
	if !ok {
		return logged(errNotHere)
	}
	if strings.HasPrefix(ch, "C") {
		if err := b.takeOut(ch, u.MRI, "remover do canal"); err != nil {
			return err
		}
		b.regroup(ch, nil, user)
		return nil
	}
	if !b.expect(ch, nil, u.MRI) {
		if err := b.drop(ch, u.MRI, "remover do grupo"); err != nil {
			return err
		}
	}
	b.regroup(ch, nil, user)
	return nil
}

// regroup is who is in a group after some came or one went. Start looks for a
// chat by its people: with the ones from before, a message meant for them would
// go to a group somebody else has joined.
func (b *Bridge) regroup(ch string, came []string, gone string) {
	b.umu.Lock()
	defer b.umu.Unlock()
	now := slices.DeleteFunc(slices.Clone(b.members[ch]), func(id string) bool { return id == gone })
	for _, id := range came {
		if !slices.Contains(now, id) {
			now = append(now, id)
		}
	}
	b.members[ch] = now
}

func (b *Bridge) drop(ch, mri, what string) error {
	conv, err := b.group(ch)
	if err != nil {
		return err
	}
	ctx, cancel := b.writing()
	defer cancel()
	return logged(b.remote.thread(ctx, what, "DELETE", conv, "/members/"+url.PathEscape(mri), nil))
}

// Invite adds people to a group chat. They don't get what was said before:
// sharing the past is a choice the interface doesn't offer.
func (b *Bridge) Invite(ch string, users []string) error {
	defer b.forgetRolls()
	if strings.HasPrefix(ch, "C") {
		if _, _, private := b.private(ch); private {
			return b.addToChannel(ch, users)
		}
		return b.addToTeam(ch, users)
	}
	conv, err := b.group(ch)
	if err != nil {
		return err
	}
	var mris []string
	for _, id := range users {
		u, ok := b.person(id)
		if !ok || !strings.HasPrefix(u.MRI, "8:") {
			return logged(errNotHere)
		}
		mris = append(mris, u.MRI)
	}
	if !b.expect(ch, mris, "") {
		ctx, cancel := b.writing()
		defer cancel()
		if err := logged(b.remote.thread(ctx, "convidar", "PUT", conv, "/members", newMembers(mris))); err != nil {
			return err
		}
	}
	b.regroup(ch, users, "")
	return nil
}

func newMembers(mris []string) obj {
	var members []obj
	for _, m := range mris {
		members = append(members, obj{"id": m, "role": "Admin", "shareHistoryTime": -1})
	}
	return obj{"members": members}
}

func (b *Bridge) Rename(ch, name string) error {
	if strings.HasPrefix(ch, "C") {
		return b.renameChannel(ch, name)
	}
	conv, err := b.group(ch)
	if err != nil {
		return err
	}
	if len([]rune(name)) > 250 || strings.Contains(name, ":") { // Teams' own limits
		return logged(errNotHere)
	}
	ctx, cancel := b.writing()
	defer cancel()
	return logged(b.remote.thread(ctx, "renomear", "PUT", conv, "/properties?name=topic", obj{"topic": name}))
}

var (
	spans = regexp.MustCompile(`</?span[^>]*>`)
	// where a picture was, in the text of a message made from Teams' own
	pictureLink = regexp.MustCompile(`(?:<br ?/?>)?<a [^>]*href="https://[^"]*/v1/objects/[^"]*"[^>]*>[^<]*</a>`)
)

// forwarded puts the message a forward links to in the text itself: the
// link is this app's own, and would lead nobody anywhere. Its pictures are
// copied for conv's people, who couldn't see the first ones; its documents
// (what sendWith takes) stay where they are, with the access they have.
func (b *Bridge) forwarded(ctx context.Context, conv, content string) (text, files string, err error) {
	link := b.ownLink()
	var docs []obj
	pics := ""
	text = link.ReplaceAllStringFunc(content, func(s string) string {
		p := link.FindStringSubmatch(s)
		m, ok := b.sess.World.Message(p[1], p[2]+"."+p[3])
		if !ok {
			return tr("(mensagem que não foi possível encaminhar)")
		}
		files, text := m.Files, ""
		if m.Text != "" || len(files) > 0 || !slices.ContainsFunc(m.Attachments, func(a slack.Attachment) bool { return a.IsShare }) {
			text = b.passed(b.nameOf(m.User), m.Blocks, m.Text)
		}
		for _, a := range m.Attachments {
			if !a.IsShare && len(a.Blocks) > 0 {
				text += b.cardText(a.Blocks, plainText(m.Text))
			}
		}
		for _, a := range m.Attachments { // what it forwards
			if !a.IsShare {
				continue
			}
			var blocks json.RawMessage
			if len(a.MessageBlocks) > 0 {
				blocks = a.MessageBlocks[0].Message.Blocks
			}
			files, text = append(slices.Clone(files), a.Files...), text+b.passed(orDefault(b.nameOf(a.AuthorID), a.AuthorName), blocks, a.Text)
		}
		for _, f := range files {
			key, picture := strings.CutPrefix(f.URLPrivate, b.base+"img/teams/media/")
			switch {
			case err != nil:
			case f.Mode == "email":
				text += `<p><strong>` + html.EscapeString(f.Subject) + `</strong></p><p>` + inLines(clip(f.PlainText, 4000)) + `</p>`
				if safeURL(f.URLPrivate) {
					docs = append(docs, document{Name: f.Name + ".eml", URL: f.URLPrivate, UID: uuid()}.property())
				}
			case isClip(f.URLPrivate): // it plays only where it is
				text += `<p>` + html.EscapeString(f.Title)
				if at := b.linkTo(p[1], p[2]+"."+p[3]); at != "" {
					text += ` (<a href="` + html.EscapeString(at) + `">` + say("open in Teams", "abrir no Teams") + `</a>)`
				}
				text += `</p>`
			case picture:
				var html string
				if html, err = b.copyPicture(ctx, conv, key, f.Name); err == nil {
					pics += html
				}
			case safeURL(f.URLPrivate):
				docs = append(docs, document{Name: f.Name, URL: f.URLPrivate, UID: uuid()}.property())
			}
		}
		return `<blockquote>` + text + `</blockquote>`
	})
	if err != nil {
		return "", "", err
	}
	if len(docs) > 0 {
		raw, _ := json.Marshal(docs)
		files = string(raw)
	}
	return text + pics, files, nil
}

// inLines is a plain text in a message.
func inLines(s string) string { return strings.ReplaceAll(html.EscapeString(s), "\n", "<br>") }

// dated is a date in a card. In a text it can't say "tomorrow": it is read later.
var dated = regexp.MustCompile(`<!date\^[^|>]*\|([^>]*)>`)

// cardText is a card's words and links, for where the card itself can't go, but for
// what it begins with that was said already.
func (b *Bridge) cardText(blocks json.RawMessage, already string) string {
	var list []any
	if json.Unmarshal(blocks, &list) != nil {
		return ""
	}
	links := ""
	var walk func(v any) any
	walk = func(v any) any {
		switch v := v.(type) {
		case string:
			return dated.ReplaceAllString(v, "$1")
		case []any:
			for i := range v {
				v[i] = walk(v[i])
			}
		case map[string]any:
			for k := range v {
				v[k] = walk(v[k])
			}
			at, _ := v["url"].(string)
			label, _ := v["text"].(map[string]any)
			if name, _ := label["text"].(string); v["type"] == "button" && name != "" && safeURL(at) {
				links += `<p><a href="` + html.EscapeString(at) + `">` + html.EscapeString(shortcode.ReplaceAllStringFunc(name, func(s string) string { return emojiText(strings.Trim(s, ":")) })) + `</a></p>`
			}
		}
		return v
	}
	raw, err := json.Marshal(walk(list))
	if err != nil {
		return ""
	}
	doc := richtext.FromMessage(cardNames{b}, &slack.Message{Blocks: raw})
	for i := range doc.Blocks {
		if bl := &doc.Blocks[i]; bl.Kind == richtext.Context { // it has its words twice
			bl.Children = nil
		}
	}
	var to, names []string // the links, out of the way of the escaping
	said := richtext.PlainTextWith(doc, func(s richtext.Span) (string, bool) {
		if s.Kind != richtext.Link || !safeURL(s.URL) || s.Text == "" {
			return "", false
		}
		to, names = append(to, `<a href="`+html.EscapeString(s.URL)+`">`+html.EscapeString(s.Text)+`</a>`), append(names, s.Text)
		return "\x02" + strconv.Itoa(len(to)-1) + "\x02", true
	})
	with := func(links []string, s string) string {
		return mdKept.ReplaceAllStringFunc(s, func(m string) string {
			if n, err := strconv.Atoi(strings.Trim(m, "\x02")); err == nil && n < len(links) {
				return links[n]
			}
			return ""
		})
	}
	said = strings.TrimSpace(said)
	lines, told, n := strings.Split(said, "\n"), strings.Split(strings.TrimSpace(already), "\n"), 0
	for n < len(told) && n < len(lines) && with(names, lines[n]) == told[n] {
		n++
	}
	if n == len(told) {
		said = strings.TrimSpace(strings.Join(lines[n:], "\n"))
	}
	if said != "" {
		said = "<p>" + with(to, inLines(said)) + "</p>"
	}
	return said + links
}

// cardNames has a card's mentions read as names.
type cardNames struct{ b *Bridge }

func (n cardNames) UserName(id string) string { return n.b.nameOf(id) }
func (cardNames) ChannelName(string) string   { return "" }
func (cardNames) UsergroupName(string) string { return "" }
func (cardNames) Emoji(name string) (url, text string, ok bool) {
	text = emojiText(name)
	return "", text, !strings.HasPrefix(text, ":")
}
func (cardNames) SelfID() string { return "" }

// passed is what somebody wrote, to be sent in another message: their name, and
// the text without what only works where it was.
func (b *Bridge) passed(name string, blocks json.RawMessage, text string) string {
	content := ""
	switch {
	case bytes.Contains(blocks, []byte(`"type":"markdown"`)): // an agent's
		content = b.cardText(blocks, "")
	case text != "" || len(blocks) > 0:
		content, _ = toTeams(blocks, text, b.who, b.emojiHTML)
	}
	return `<p><strong>` + html.EscapeString(name) + `</strong></p>` + pictureLink.ReplaceAllString(spans.ReplaceAllString(content, ""), "")
}

// copyPicture sends a picture a message showed to another conversation.
func (b *Bridge) copyPicture(ctx context.Context, conv, key, name string) (string, error) {
	data, _, ok := b.media(key)
	if !ok {
		return "", errors.New("teams: a imagem da mensagem encaminhada não carregou")
	}
	c, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	pics, _, err := b.enclose(ctx, "", conv, []demo.Upload{{Name: name, Data: data, Width: c.Width, Height: c.Height}})
	return pics, err
}

// settled brings what the viewer muted or left unread on another device.
func (b *Bridge) settled(ch string, c rawConversation) {
	b.mu.Lock()
	was, on := b.muted[ch], c.Properties.Alerts == "false"
	turned := c.Properties.Alerts != "" && was != on
	if turned {
		b.muted[ch] = on
	}
	b.mu.Unlock()
	if turned && !strings.HasPrefix(ch, "C") {
		b.sess.World.SetMuted(ch, on)
	}
}
