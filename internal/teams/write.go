package teams

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"html"
	"log"
	"maps"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/slack"
)

// What the viewer writes. Each write is one request, never repeated on its
// own: a message whose answer was lost may have arrived.

var writePath = regexp.MustCompile(`^/api/chatsvc/[a-z0-9-]+/v1/users/ME/conversations/([^/]+)(/messages|/messages/forward|/messages/[0-9]+|/messages/[0-9]+/properties|/properties)$`)

var feedRead = regexp.MustCompile(`^/api/chatsvc/[a-z0-9-]+/v1/users/ME/conversations/48:notifications/messages/[0-9]+/properties$`)

// allowedWrite is the rule for writes: a message, its edit, its deletion, a
// reaction and the read mark, in a chat or a channel.
func (r *Remote) allowedWrite(method, raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || !teamsHost(u.Hostname()) {
		return false
	}
	if threadsPath.MatchString(u.EscapedPath()) {
		return method == "POST" && u.RawQuery == "" && r.only == ""
	}
	if r.only == "" && (allowedApps(method, u) || allowedSettings(method, u) || allowedChannels(method, u) || allowedLater(method, u) || allowedFolders(method, u) || allowedTags(method, u) || allowedEmoji(method, u)) {
		return true
	}
	if ok, known := r.allowedPins(method, u); known {
		return ok
	}
	if r.only == "" && feedRead.MatchString(u.Path) {
		return method == "PUT" && u.RawQuery == "name=isread"
	}
	m := writePath.FindStringSubmatch(u.EscapedPath())
	if m == nil {
		return false
	}
	conv, err := url.PathUnescape(m[1])
	if err != nil || !strings.HasPrefix(conv, "19:") && conv != notesID || strings.Contains(conv, "/") {
		return false
	}
	if plain, _, _ := strings.Cut(conv, ";"); r.only != "" && plain != r.only {
		return false
	}
	q := u.RawQuery
	switch {
	case m[2] == "/messages":
		return method == "POST" && q == ""
	case m[2] == "/messages/forward": // who gets it is in what is sent
		return method == "POST" && q == "" && r.only == "" && !strings.Contains(conv, ";")
	case m[2] == "/properties":
		return method == "PUT" && (q == "name=consumptionhorizon" || q == "name="+bookmark || q == "name=alerts" && !strings.Contains(conv, ";"))
	case strings.HasSuffix(m[2], "/properties"):
		return (method == "PUT" || method == "DELETE") && q == "name=emotions"
	}
	return method == "PUT" && q == "" || method == "DELETE" && q == "behavior=softDelete"
}

func (r *Remote) conversation(conv, thread string) string {
	if thread != "" {
		conv += ";messageid=" + thread
	}
	return r.chat + "/v1/users/ME/conversations/" + url.PathEscape(conv)
}

func (r *Remote) send(ctx context.Context, conv, thread, content, name string, mentions []Mention) (string, error) {
	return r.sendWith(ctx, conv, thread, content, name, mentions, "", "")
}

// clientID is the number Teams knows a send by: the same for each try of
// one, so what did arrive can be told from what didn't.
func clientID(try string) (string, error) {
	if try == "" {
		id, err := rand.Int(rand.Reader, big.NewInt(9e18))
		if err != nil {
			return "", err
		}
		return id.String(), nil
	}
	h := sha256.Sum256([]byte(try))
	return strconv.FormatUint(binary.BigEndian.Uint64(h[:8])%9e18, 10), nil
}

// arrived looks for an earlier try of a send, made at since or later: among the last
// messages when that is zero.
func (r *Remote) arrived(ctx context.Context, conv, thread, try string, since time.Time) (id string, err error) {
	want, err := clientID(try)
	if err != nil {
		return "", err
	}
	target := r.messagesURL(conv, thread, 50)
	for range arrivedPages {
		p, err := r.messages(ctx, target)
		if err != nil {
			return "", err
		}
		past := since.IsZero() || p.older == "" || !slices.ContainsFunc(p.messages, func(m rawMessage) bool {
			at, err := strconv.ParseInt(m.ID, 10, 64)
			return err != nil || !time.UnixMilli(at).Before(since.Add(-10*time.Minute)) // the two clocks may differ
		})
		for _, m := range p.messages {
			if m.ClientID == want {
				return m.ID, nil
			}
		}
		if past {
			break
		}
		target = p.older
	}
	return "", nil
}

// arrivedPages is how far back a send is looked for.
const arrivedPages = 40

// linksKey has a message's link previews, as Teams keeps them, in its context.
type linksKey struct{}

// sendWith is send with documents, as sendDocuments returns them. try names
// the send, when it may come again.
func (r *Remote) sendWith(ctx context.Context, conv, thread, content, name string, mentions []Mention, files, try string) (string, error) {
	msg, err := newMessage(ctx, content, name, mentions, files, try)
	if err != nil {
		return "", err
	}
	var res struct {
		Arrival flexInt `json:"OriginalArrivalTime"`
		ID      flexInt `json:"id"`
	}
	if err = r.do(ctx, "envio", "POST", audIC3, r.conversation(conv, thread)+"/messages", msg, &res); err != nil {
		return "", err
	}
	if res.Arrival == 0 {
		res.Arrival = res.ID
	}
	if res.Arrival == 0 {
		return "", errors.New("teams: o envio não devolveu a mensagem")
	}
	return strconv.FormatInt(int64(res.Arrival), 10), nil
}

// newMessage is a message to send, as Teams has it.
func newMessage(ctx context.Context, content, name string, mentions []Mention, files, try string) (obj, error) {
	level, _ := ctx.Value(importanceKey{}).(string)
	props := obj{"importance": level, "subject": ""}
	if files != "" {
		props["files"] = files
	}
	if links, _ := ctx.Value(linksKey{}).(string); links != "" {
		props["links"] = links
	}
	if len(mentions) > 0 {
		raw, _ := json.Marshal(mentions)
		props["mentions"] = string(raw)
	}
	id, err := clientID(try)
	return obj{"clientmessageid": id, "content": content, "messagetype": "RichText/Html", "contenttype": "text",
		"imdisplayname": name, "amsreferences": clipRefs(content), "properties": props}, err
}

// edit replaces a message, its properties too: props are the ones it keeps.
func (r *Remote) edit(ctx context.Context, conv, id, content string, mentions []Mention, props obj) error {
	props["edittime"] = strconv.FormatInt(time.Now().UnixMilli(), 10)
	if len(mentions) > 0 {
		raw, _ := json.Marshal(mentions)
		props["mentions"] = string(raw)
	}
	return r.do(ctx, "edição", "PUT", audIC3, r.conversation(conv, "")+"/messages/"+id,
		obj{"id": id, "content": content, "messagetype": "RichText/Html", "contenttype": "text", "properties": props}, nil)
}

func (r *Remote) remove(ctx context.Context, conv, id string) error {
	return r.do(ctx, "exclusão", "DELETE", audIC3, r.conversation(conv, "")+"/messages/"+id+"?behavior=softDelete", nil, nil)
}

func (r *Remote) react(ctx context.Context, conv, id, key string, add bool) error {
	method, emotion := "PUT", obj{"key": key, "value": time.Now().UnixMilli()}
	if !add {
		method, emotion = "DELETE", obj{"key": key}
	}
	return r.do(ctx, "reação", method, audIC3, r.conversation(conv, "")+"/messages/"+id+"/properties?name=emotions", obj{"emotions": emotion}, nil)
}

func (r *Remote) read(ctx context.Context, conv, until string) error {
	return r.do(ctx, "leitura", "PUT", audIC3, r.conversation(conv, "")+"/properties?name=consumptionhorizon",
		obj{"consumptionhorizon": until + ";" + strconv.FormatInt(time.Now().UnixMilli(), 10) + ";0"}, nil)
}

// ---- demo.Remote: what the client asks for ----

var errNotHere = errors.New("teams: esta ação ainda não funciona aqui")

func (b *Bridge) writing() (context.Context, context.CancelFunc) {
	return context.WithTimeout(b.ctx, 30*time.Second)
}

// Failed is told of what Teams refused, for the project's reports.
var Failed = func(error) {}

func logged(err error) error {
	if err != nil {
		log.Printf("teams: %v", err)
		if errors.As(err, new(statusError)) {
			Failed(err)
		}
	}
	return err
}

func (b *Bridge) Send(ch string, m slack.Message) (string, error) { return b.send(ch, m, "") }

// unsure reports whether a send that failed may have arrived all the same: its
// answer was lost, or a server on the way gave up waiting for it.
func unsure(err error) bool {
	var st statusError
	return err != nil && (!errors.As(err, &st) || st.status >= 500 || st.status == http.StatusRequestTimeout)
}

// doubted is the client's id for a send whose answer was lost, by the number Teams has of
// it: the message came all the same, and the client shows one that failed in its place.
func (b *Bridge) doubted(number string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	for try, id := range b.doubt {
		if n, err := clientID(try); err == nil && n == number {
			return id
		}
	}
	return ""
}

// tryOf names a send the client doesn't name: the same as last time when that
// one may have arrived, which again tells.
func (b *Bridge) tryOf(parts ...string) (key, try string, again bool) {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	key = string(h[:])
	b.mu.Lock()
	defer b.mu.Unlock()
	if try, again = b.retry[key]; !again {
		try = "tack-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return key, try, again
}

// keepTry has the next send of key be the same try, or a new one when "".
func (b *Bridge) keepTry(key, try string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if delete(b.retry, key); try != "" {
		b.retry[key] = try
	}
}

type importanceKey struct{}

// send is Send with Teams' importance: "", high or urgent.
func (b *Bridge) send(ch string, m slack.Message, importance string) (string, error) {
	if ch == agentConv {
		return b.told(m)
	}
	if _, ok := b.convOf(ch); !ok {
		return "", logged(errNotHere)
	}
	content, ms := b.toTeamsIn(ch, m.Blocks, m.Text)
	return b.sendHTML(ch, m, content, ms, importance)
}

// sendHTML sends content as Teams has it, where m goes.
func (b *Bridge) sendHTML(ch string, m slack.Message, content string, ms []Mention, importance string) (string, error) {
	conv, ok := b.convOf(ch)
	if !ok {
		return "", logged(errNotHere)
	}
	thread := ""
	if m.ThreadTS != "" {
		if strings.HasPrefix(ch, "C") {
			thread = teamsID(m.ThreadTS)
		} else {
			content = b.quoted(ch, m.ThreadTS) + content
		}
	}
	ctx, cancel := b.writing()
	defer cancel()
	ctx = context.WithValue(ctx, importanceKey{}, importance)
	conv, err := b.born(ctx, ch, conv)
	if err != nil {
		return "", logged(err)
	}
	defer b.hold(conv)()
	try := m.ClientMsgID
	b.mu.Lock()
	_, again := b.doubt[try]
	b.mu.Unlock()
	if again { // the last try may have arrived with only its answer lost
		id, err := b.remote.arrived(ctx, conv, thread, try, time.Time{})
		if err != nil {
			return "", logged(err)
		}
		if id != "" {
			return slackTS(id)
		}
	}
	id := ""
	b.doubting(try, try, true) // a read that comes meanwhile may have it before the answer does
	defer func() { b.doubting(try, try, unsure(err)) }()
	from, msg, note, whole := b.forwardOf(content)
	if whole = whole && m.ThreadTS == "" && !again; whole { // what went wrong once goes as a text
		ctx := context.WithValue(ctx, linksKey{}, b.links(ctx, note))
		id, err = b.remote.forward(ctx, from, msg, conv, note, b.nameOf(b.userID(b.tenant.Self)), ms, try)
		if err != nil && !unsure(err) { // Teams doesn't forward this one
			log.Printf("teams: encaminhar: %v", err)
			whole = false
		}
	}
	if !whole {
		var files string
		if content, files, err = b.forwarded(ctx, conv, content); err != nil {
			return "", logged(err)
		}
		ctx := context.WithValue(ctx, linksKey{}, b.links(ctx, content))
		id, err = b.remote.sendWith(ctx, conv, thread, content, b.nameOf(b.userID(b.tenant.Self)), ms, files, try)
	}
	if err != nil {
		return "", logged(err)
	}
	return slackTS(id)
}

// doubting notes whether the send try, which the client knows by id, may have arrived.
func (b *Bridge) doubting(try, id string, may bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if delete(b.doubt, try); may && try != "" && id != "" {
		b.doubt[try] = id
	}
}

// quoted is Teams' reply in a chat, which has no threads: the message being
// answered goes along as a quote.
func (b *Bridge) quoted(ch, ts string) string {
	if b.isHuddleRow(ch, ts) { // nothing to quote on the other side
		return ""
	}
	m, ok := b.answered(ch, ts)
	if !ok {
		return ""
	}
	u, _ := b.person(m.User)
	id := teamsID(ts)
	text := preview(m)
	return `<blockquote itemscope="" itemtype="http://schema.skype.com/Reply" itemid="` + id + `"><strong itemprop="mri" itemid="` + html.EscapeString(u.MRI) + `">` +
		html.EscapeString(u.Name) + `</strong><span itemprop="time" itemid="` + id + `"></span><p itemprop="preview">` + html.EscapeString(text) + `</p></blockquote>`
}

// preview is what a quote of m says.
func preview(m slack.Message) string {
	text := []rune(plainText(m.Text))
	if len(text) > 200 {
		text = append(text[:200], '…')
	}
	if len(text) == 0 && len(m.Files) > 0 {
		return m.Files[0].Name
	}
	if len(text) == 0 && len(m.Attachments) > 0 && m.Attachments[0].IsShare { // it only forwards another
		return preview(slack.Message{Text: m.Attachments[0].Text, Files: m.Attachments[0].Files})
	}
	if len(text) == 0 { // a meeting, or an app's card; its importance isn't what it says
		for _, a := range m.Attachments {
			if len(a.Blocks) > 0 && a.Fallback != "" {
				return clip(a.Fallback, 200)
			}
		}
	}
	return string(text)
}

var slackLink = regexp.MustCompile(`<([^>|]+)(?:\|([^>]*))?>`)

func plainText(s string) string {
	s = slackLink.ReplaceAllStringFunc(s, func(l string) string {
		m := slackLink.FindStringSubmatch(l)
		if m[2] != "" && !cutAddress(m[2], m[1]) {
			return m[2]
		}
		return m[1]
	})
	return html.UnescapeString(s)
}

// cutAddress is whether a link's text is its own address with the middle left out, as the
// message field writes a long one (composer, shortenPasted).
func cutAddress(text, address string) bool {
	head, tail, cut := strings.Cut(text, "[…]")
	return cut && head != "" && strings.HasPrefix(address, head) && strings.HasSuffix(address, tail)
}

func (b *Bridge) Edit(ch, ts string, m slack.Message) error {
	conv, ok := b.convOf(ch)
	if !ok {
		return logged(errNotHere)
	}
	ctx, cancel := b.writing()
	defer cancel()
	_, err := b.sendAgain(ctx, ch, conv, ts, func() slack.Message { return m }, nil)
	return logged(err)
}

// sendAgain sends a message of the viewer's again with this text, and with the files that
// files leaves it (nil: all it has). It returns the message as it is then.
func (b *Bridge) sendAgain(ctx context.Context, ch, conv, ts string, text func() slack.Message, files *refiling) (rawMessage, error) {
	defer b.rewriting(conv, ts)()
	old, content, ms, props, err := b.asEdited(ctx, ch, conv, ts, text(), files)
	if err != nil {
		return old, err
	}
	if links := b.linksAfter(ctx, old, content); links != "" {
		props["links"] = links
	}
	if err := b.remote.edit(ctx, conv, teamsID(ts), content, ms, props); err != nil {
		return old, err
	}
	old.Content, old.Properties = content, maps.Clone(old.Properties)
	if docs, ok := props["files"]; ok {
		old.Properties["files"], _ = json.Marshal(docs)
	}
	return old, nil
}

// asEdited is what to send so that a message says m, and the message as it is in Teams now:
// what this can't show would be lost otherwise.
func (b *Bridge) asEdited(ctx context.Context, ch, conv, ts string, m slack.Message, files *refiling) (old rawMessage, content string, ms []Mention, props obj, err error) {
	content, ms = toTeams(m.Blocks, m.Text, b.whoIn(ch), b.emojiHTML)
	if content == "<p></p>" { // only its files are left
		content = ""
	}
	if old, err = b.remote.one(ctx, conv, teamsID(ts)); err != nil {
		return
	}
	was := ""
	if shown, ok := b.sess.World.Message(ch, ts); ok {
		was, _ = toTeams(shown.Blocks, shown.Text, b.whoIn(ch), b.emojiHTML)
	}
	content, props, err = editedWith(old, was, content, files)
	return
}

func (b *Bridge) Delete(ch, ts string) error {
	conv, ok := b.convOf(ch)
	if !ok {
		return logged(errNotHere)
	}
	ctx, cancel := b.writing()
	defer cancel()
	return logged(b.remote.remove(ctx, conv, teamsID(ts)))
}

func (b *Bridge) React(ch, ts, name string, add bool) error {
	conv, ok := b.convOf(ch)
	key, known := b.reactionKey(name)
	if !ok || !known || b.isHuddleRow(ch, ts) {
		return logged(errNotHere)
	}
	ctx, cancel := b.writing()
	defer cancel()
	if add {
		return logged(b.remote.react(ctx, conv, teamsID(ts), key, true))
	}
	var errs []error
	for _, k := range b.reactedAs(ctx, conv, teamsID(ts), name, key) {
		errs = append(errs, b.remote.react(ctx, conv, teamsID(ts), k, false))
	}
	return logged(errors.Join(errs...))
}

// reactedAs is which of Teams' reactions of the viewer's are name here. In Teams itself
// another that looks the same may have been picked, or one with a skin tone; key is ours.
func (b *Bridge) reactedAs(ctx context.Context, conv, id, name, key string) []string {
	m, err := b.remote.one(ctx, conv, id)
	if err != nil {
		return []string{key}
	}
	var all []Emotion
	inner(m.Properties["emotions"], &all)
	var keys []string
	for _, e := range all {
		if n, ok := b.reactionName(e.Key); ok && n == name && slices.ContainsFunc(e.Users, func(u EmotionUser) bool { return b.userID(u.MRI) == demo.SelfID }) {
			keys = append(keys, e.Key)
		}
	}
	if len(keys) == 0 {
		return []string{key}
	}
	return keys
}

const readTries = 5

var readRest = 5 * time.Second

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// Read tells Teams how far the viewer read, until it takes it.
func (b *Bridge) Read(ch, ts string) {
	conv, ok := b.convOf(ch)
	until := teamsID(ts)
	if !ok || until < "1" {
		return
	}
	b.mu.Lock()
	before := b.readTo[ch]
	ahead := until > before
	if ahead {
		b.readTo[ch] = until
	}
	mark := b.own.marks[ch]
	_, back := marked(mark)
	back = back && ahead
	clear := cleared()
	if back {
		b.own.marks[ch] = clear
	}
	b.mu.Unlock()
	if !ahead {
		return
	}
	over := b.telling(ch)
	b.mu.Lock()
	b.reads[ch].at = time.Now().UnixMilli()
	b.mu.Unlock()
	go func() {
		defer over()
		var err error
		told := false
		for try := range readTries {
			if try > 0 && !sleep(b.ctx, time.Duration(try*try)*readRest) {
				return
			}
			b.mu.Lock()
			passed := b.readTo[ch] != until // read further meanwhile, or left unread again
			b.mu.Unlock()
			if passed {
				return
			}
			ctx, cancel := b.writing()
			if !told {
				err = logged(b.remote.read(ctx, conv, until))
				told = err == nil
			}
			if told && back { // it was left unread on purpose, and now is read
				err = logged(b.remote.property(ctx, "leitura", conv, bookmark, clear))
			}
			cancel()
			if err == nil || isStatus(err, 403) || isStatus(err, 404) {
				break
			}
		}
		if err != nil { // the next look at it tells Teams
			b.mu.Lock()
			if b.readTo[ch] == until {
				b.readTo[ch] = before
				if back {
					b.own.marks[ch] = mark
				}
			}
			b.mu.Unlock()
		}
	}()
}
