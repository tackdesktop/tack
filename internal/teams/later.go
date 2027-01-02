package teams

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"math/big"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/slack"
)

// Messages to be sent at a time, and saved messages. Teams keeps both: a
// scheduled message goes out with this app closed, and either shows on the
// viewer's other devices.

var _ demo.Later = (*Bridge)(nil)

const savedConv = "48:saved"

var (
	draftsPath = regexp.MustCompile(`^/api/chatsvc/[a-z0-9-]+/v1/users/ME/drafts(?:/[A-Za-z0-9%:._@-]+)?$`)
	savePath   = regexp.MustCompile(`^/api/chatsvc/[a-z0-9-]+/v1/users/ME/conversations/([^/]+)/rcmetadata/[0-9]+$`)
)

func allowedLater(method string, u *url.URL) bool {
	p := u.EscapedPath()
	if u.RawQuery != "" {
		return false
	}
	if draftsPath.MatchString(p) {
		if strings.HasSuffix(p, "/drafts") {
			return method == "POST"
		}
		return method == "PUT" || method == "DELETE"
	}
	m := savePath.FindStringSubmatch(p)
	if m == nil {
		return false
	}
	conv, err := url.PathUnescape(m[1])
	return err == nil && method == "PUT" && (strings.HasPrefix(conv, "19:") || conv == notesID)
}

// booked is a message Teams will send.
type booked struct {
	id, client string // Teams' id for it, and the one it was made with
	at         time.Time

	sum, pics, docs string // its files, and what the message says of them
	content         string // what Teams has of it; "" until it is seen there

	quotes []*html.Node // what it answers, when it came from there
}

// rebooking is held while the viewer changes what is scheduled: a list read before
// that, or in the middle of it, says nothing of what is there after.
func (b *Bridge) rebooking() (done func()) {
	turn := func(n int) {
		b.mu.Lock()
		b.booking += n
		b.bookTurn++
		b.mu.Unlock()
	}
	turn(1)
	return func() { turn(-1) }
}

var plansSoon = time.Second // notices come in bursts

// plansChanged reads what is scheduled again, in a moment.
func (b *Bridge) plansChanged() {
	l := b.live
	l.mu.Lock()
	on := l.replanning
	l.replanning = true
	l.mu.Unlock()
	if on {
		return
	}
	wait := plansSoon
	go func() {
		ok := sleep(b.ctx, wait)
		l.mu.Lock()
		l.replanning = false // what comes from here on isn't in what is read now
		l.mu.Unlock()
		if ok {
			b.syncScheduled(b.ctx)
		}
	}()
}

// sumOf tells one set of files for conv from another.
func sumOf(conv string, files []demo.Upload) string {
	h := sha256.New()
	fmt.Fprintf(h, "%q", conv)
	for _, f := range files {
		if f.Own != nil {
			fmt.Fprintf(h, "%q", f.Own.ID)
		}
		fmt.Fprintf(h, "%q %d ", f.Name, len(f.Data))
		h.Write(f.Data)
	}
	return hex.EncodeToString(h.Sum(nil))
}

type rawDraft struct {
	ID      string  `json:"id"`
	Client  flexStr `json:"clientmessageid"`
	Type    string  `json:"draftType"`
	Thread  string  `json:"innerThreadId"`
	Content string  `json:"content"`
	Details struct {
		SendAt flexInt `json:"sendAt"`
	} `json:"draftDetails"`
	Properties struct {
		Mentions   string          `json:"mentions"`
		Files      json.RawMessage `json:"files"`
		DeleteTime json.RawMessage `json:"deletetime"`
	} `json:"properties"`
}

// says is all there is of it, to tell whether it changed.
func (d rawDraft) says() string { return d.Content + string(d.Properties.Files) }

// answers are the messages it quotes as what it answers.
func (d rawDraft) answers() []*html.Node {
	quotes, _ := partsOf(rawMessage{MessageType: "RichText/Html", Content: d.Content})
	return quotes
}

func (d rawDraft) live() bool {
	gone := string(d.Properties.DeleteTime)
	return d.Type == "ScheduledDraft" && d.ID != "" && d.Content != "" && d.Details.SendAt > 0 && (gone == "" || gone == "null")
}

func (r *Remote) scheduled(ctx context.Context) ([]rawDraft, error) {
	var res struct {
		Drafts []rawDraft `json:"drafts"`
	}
	since := strconv.FormatInt(time.Now().Add(-8*24*time.Hour).UnixMilli(), 10)
	err := r.do(ctx, "mensagens agendadas", "GET", audIC3, r.chat+"/v1/users/ME/drafts?view=msnp24Equivalent&pageSize=200&startTime="+since, nil, &res)
	if isStatus(err, 404) {
		return nil, nil
	}
	out := res.Drafts[:0]
	roamed := int32(0)
	for _, d := range res.Drafts {
		if d.live() {
			out = append(out, d)
		} else if d.Type == "RoamedDraft" {
			roamed++
		}
	}
	// Teams keeps drafts for every device where the organization has that on, and
	// Tack doesn't read them yet: this says whether it does.
	if err == nil && r.roamed.Swap(roamed) != roamed {
		log.Printf("teams: %d rascunhos guardados no Teams por outros aparelhos", roamed)
	}
	return out, err
}

func (b *Bridge) Scheduled(draft string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.booked[draft]
	return ok
}

func (b *Bridge) Schedule(draft, ch, thread string, m slack.Message, files []demo.Upload, at time.Time) error {
	conv, ok := b.convOf(ch)
	if !ok || ch == agentConv || ch == calConv {
		return logged(errNotHere)
	}
	defer b.rebooking()()
	content, ms := b.toTeamsIn(ch, m.Blocks, m.Text)
	size := 0
	for _, f := range files {
		size += len(f.Data)
	}
	ctx, cancel := b.sending(size)
	defer cancel()
	conv, err := b.born(ctx, ch, conv)
	if err != nil {
		return logged(err)
	}
	content, attached, err := b.forwarded(ctx, conv, content)
	if err != nil {
		return logged(err)
	}
	sum := sumOf(conv, files)
	b.mu.Lock()
	was, again := b.booked[draft]
	b.mu.Unlock()
	for _, q := range was.quotes { // here it is only words
		content, _ = swapQuote(content, q)
	}
	pics, docs := was.pics, was.docs
	if len(files) > 0 && (!again || was.sum != sum) { // changing the time doesn't send them again
		if pics, docs, err = b.enclose(ctx, ch, conv, files); err != nil {
			return logged(err)
		}
	} else if len(files) == 0 {
		pics, docs = "", ""
	}
	content, attached = content+pics, joinFiles(attached, docs)
	if thread != "" {
		if strings.HasPrefix(ch, "C") {
			conv += ";messageid=" + teamsID(thread)
		} else {
			content = b.quoted(ch, thread) + content
		}
	}
	client := was.client
	if !again {
		n, err := rand.Int(rand.Reader, big.NewInt(9e18))
		if err != nil {
			return logged(err)
		}
		client = n.String()
	}
	props := obj{"importance": "", "subject": ""}
	if len(ms) > 0 {
		raw, _ := json.Marshal(ms)
		props["mentions"] = string(raw)
	}
	if attached != "" {
		props["files"] = attached
	}
	if links := b.links(ctx, content); links != "" {
		props["links"] = links
	}
	msg := obj{"clientmessageid": client, "content": content, "messagetype": "RichText/Html", "contenttype": "text",
		"imdisplayname": b.nameOf(b.userID(b.tenant.Self)), "amsreferences": clipRefs(content), "properties": props}
	body := obj{"draftDetails": obj{"sendAt": strconv.FormatInt(at.UnixMilli(), 10)}, "draftType": "ScheduledDraft", "innerThreadId": conv, "message": msg}
	base := b.remote.chat + "/v1/users/ME/drafts"
	if again {
		msg["id"] = was.id
		if err := b.remote.do(ctx, "agendar", "PUT", audIC3, base+"/"+url.PathEscape(was.id), body, nil); err != nil {
			return logged(err)
		}
		b.book(draft, booked{id: was.id, client: client, at: at, sum: sum, pics: pics, docs: docs, quotes: was.quotes})
		return nil
	}
	for i := 0; ; i++ {
		err := b.remote.do(ctx, "agendar", "POST", audIC3, base, body, nil)
		if err == nil {
			break
		}
		// now and then Teams doesn't find the conversation at first
		if i == 2 || !isStatus(err, 404) || !wait(ctx, time.Duration(i+1)*500*time.Millisecond) {
			return logged(err)
		}
	}
	// Teams doesn't answer which one it made
	for i := 0; i < 5; i++ {
		all, err := b.remote.scheduled(ctx)
		if err != nil {
			break
		}
		for _, d := range all {
			if string(d.Client) == client {
				b.book(draft, booked{id: d.ID, client: client, at: at, sum: sum, pics: pics, docs: docs})
				return nil
			}
		}
		if !wait(ctx, time.Duration(i+1)*400*time.Millisecond) {
			break
		}
	}
	// it is there, and will be sent: known by its other id until it is seen
	b.book(draft, booked{client: client, at: at, sum: sum, pics: pics, docs: docs})
	return nil
}

// book remembers a scheduled message.
func (b *Bridge) book(draft string, k booked) {
	b.mu.Lock()
	b.booked[draft] = k
	b.mu.Unlock()
	b.lookAfter(draft, k)
}

// lookAfter looks, after a scheduled message's time, whether it went.
func (b *Bridge) lookAfter(draft string, k booked) {
	time.AfterFunc(max(time.Until(k.at), 0)+5*time.Second, func() {
		b.mu.Lock()
		now, ok := b.booked[draft]
		b.mu.Unlock()
		if ok && now.at.Equal(k.at) && b.ctx.Err() == nil { // else another look is coming
			b.syncScheduled(b.ctx)
		}
	})
}

func (b *Bridge) Unschedule(draft string) error {
	b.mu.Lock()
	k, ok := b.booked[draft]
	b.mu.Unlock()
	if !ok {
		return nil
	}
	defer b.rebooking()()
	ctx, cancel := b.writing()
	defer cancel()
	if k.id == "" {
		all, err := b.remote.scheduled(ctx)
		if err != nil {
			return logged(err)
		}
		for _, d := range all {
			if string(d.Client) == k.client {
				k.id = d.ID
			}
		}
	}
	if k.id != "" {
		err := b.remote.do(ctx, "cancelar agendamento", "DELETE", audIC3, b.remote.chat+"/v1/users/ME/drafts/"+url.PathEscape(k.id), nil, nil)
		if err != nil && !isStatus(err, 404) {
			return logged(err)
		}
	}
	b.mu.Lock()
	delete(b.booked, draft)
	b.mu.Unlock()
	return nil
}

// syncScheduled brings what was scheduled or changed elsewhere and ends what went
// out.
func (b *Bridge) syncScheduled(ctx context.Context) {
	b.bookMu.Lock()
	defer b.bookMu.Unlock()
	b.mu.Lock()
	turn, busy := b.bookTurn, b.booking > 0
	b.mu.Unlock()
	if busy {
		b.plansChanged()
		return
	}
	all, err := b.remote.scheduled(ctx)
	if err != nil {
		log.Printf("teams: %v", err)
		return
	}
	there := map[string]rawDraft{}
	for _, d := range all {
		there[string(d.Client)] = d
	}
	b.mu.Lock()
	if b.bookTurn != turn {
		b.mu.Unlock()
		b.plansChanged()
		return
	}
	mine := map[string]bool{}
	var gone []string
	other := map[string]rawDraft{}
	for draft, k := range b.booked {
		mine[k.client] = true
		d, still := there[k.client]
		switch {
		case !still:
			gone = append(gone, draft)
			delete(b.booked, draft)
		case k.content == "" || k.id == "":
			k.id, k.content = d.ID, d.says()
			if moved(k.at, d) {
				other[draft] = d
			}
			b.booked[draft] = k
		case k.content != d.says() || moved(k.at, d):
			other[draft] = d
		}
	}
	b.mu.Unlock()
	for _, draft := range gone { // first: nothing else knows of them any more
		b.sess.World.ScheduledSent(draft)
	}
	for draft, d := range other {
		b.mu.Lock()
		k, ok := b.booked[draft]
		if !ok || b.bookTurn != turn { // the viewer has just changed it
			b.mu.Unlock()
			b.plansChanged()
			return
		}
		was := k
		k.content, k.at = d.says(), time.UnixMilli(int64(d.Details.SendAt))
		b.booked[draft] = k
		b.mu.Unlock()
		b.lookAfter(draft, k)
		if was.content != d.says() && (k.docs == "" || len(d.Properties.Files) > 0) {
			if m, ok := b.worded(d); ok {
				conv, _, _ := strings.Cut(d.Thread, ";messageid=")
				b.mu.Lock()
				k.sum, k.pics, k.docs = b.itsFiles(conv, m.Files)
				k.quotes = d.answers()
				b.booked[draft] = k
				b.mu.Unlock()
				b.sess.World.ChangeScheduled(draft, &m, k.at)
				continue
			}
		}
		b.sess.World.ChangeScheduled(draft, nil, k.at)
	}
	for client, d := range there {
		conv, root, _ := strings.Cut(d.Thread, ";messageid=")
		ch, ok := b.idOf(conv)
		if mine[client] || !ok {
			continue
		}
		m, ok := b.worded(d)
		if !ok {
			continue
		}
		thread := ""
		if root != "" {
			thread, _ = slackTS(root)
		}
		at := time.UnixMilli(int64(d.Details.SendAt))
		k := booked{id: d.ID, client: client, at: at, content: d.says(), quotes: d.answers()}
		b.mu.Lock()
		k.sum, k.pics, k.docs = b.itsFiles(conv, m.Files)
		b.mu.Unlock()
		b.book(b.sess.World.AddScheduled(ch, thread, m, at), k)
	}
}

// sentFile is what a message in Teams says of a file of its own: a picture at the end of the
// text, or a document in the list of them.
type sentFile struct{ picture, document string }

// FileSaid is demo.OwnFiles: what a scheduled message said of its file id.
func (b *Bridge) FileSaid(id string) string {
	b.mu.Lock()
	own := b.sentOn[id]
	b.mu.Unlock()
	switch {
	case own.picture != "":
		return "p" + own.picture
	case own.document != "":
		return "d" + own.document
	}
	return ""
}

// FileAgain is demo.OwnFiles: f is that file in this run too.
func (b *Bridge) FileAgain(f slack.File, said string) slack.File {
	own := sentFile{}
	if p, ok := strings.CutPrefix(said, "p"); ok {
		own.picture = p
		if again := b.pictures("", p); len(again) == 1 { // where it is found is of each run
			again[0].ID = f.ID
			f = again[0]
		}
	} else {
		own.document = strings.TrimPrefix(said, "d")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sentOn == nil {
		b.sentOn = map[string]sentFile{}
	}
	b.sentOn[f.ID] = own
	return f
}

// itsFiles is what a scheduled message with these files says of them, and their sum, so that
// a change of its time or of its text leaves them where they are. With b.mu held.
func (b *Bridge) itsFiles(conv string, files []slack.File) (sum, pics, docs string) {
	var ups []demo.Upload
	for _, f := range files {
		ups = append(ups, demo.Upload{Name: f.Name, Own: &f})
		own := b.sentOn[f.ID]
		pics, docs = pics+own.picture, joinFiles(docs, own.document)
	}
	return sumOf(conv, ups), pics, docs
}

// moved reports whether d goes at another time than at, which here is in seconds.
func moved(at time.Time, d rawDraft) bool {
	return at.Unix() != int64(d.Details.SendAt)/1000
}

// worded is what d says, as the message it will be, with its files.
func (b *Bridge) worded(d rawDraft) (slack.Message, bool) {
	answers, who, text, content := answerOf(d.Content)
	m, ok, err := b.message(Message{ID: strconv.FormatInt(time.Now().UnixMilli(), 10), From: b.tenant.Self, MessageType: "RichText/Html", Content: content, Properties: Properties{Mentions: d.Properties.Mentions}})
	if !ok || err != nil {
		return m, false
	}
	if answers != "" {
		m.Blocks = slack.WithQuote(slack.QuoteBlock(answers, who, text), m.Blocks)
	}
	id, own := "later"+string(d.Client), map[string]sentFile{}
	m.Files = nil
	_, pictures := partsOf(rawMessage{MessageType: "RichText/Html", Content: d.Content})
	for _, n := range pictures {
		p := "<p>" + outer(n) + "</p>"
		for _, f := range b.pictures(id, p) {
			m.Files, own[f.ID] = append(m.Files, f), sentFile{picture: p}
		}
	}
	var list []json.RawMessage
	inner(d.Properties.Files, &list)
	for _, one := range list {
		raw, _ := json.Marshal([]json.RawMessage{one})
		for _, f := range filesOf(rawMessage{ID: id, Properties: map[string]json.RawMessage{"files": raw}}) {
			m.Files, own[f.ID] = append(m.Files, f), sentFile{document: string(raw)}
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sentOn == nil {
		b.sentOn = map[string]sentFile{}
	}
	maps.Copy(b.sentOn, own)
	return m, true
}

// ---- saved ----

// Save marks a message saved in Teams, or not any more.
func (b *Bridge) Save(ch, ts string, on bool) error {
	conv, ok := b.convOf(ch)
	id, err := strconv.ParseInt(teamsID(ts), 10, 64)
	if !ok || err != nil {
		return logged(errNotHere)
	}
	root := teamsID(ts)
	if m, ok := b.sess.World.Message(ch, ts); ok && m.ThreadTS != "" && strings.HasPrefix(ch, "C") {
		root = teamsID(m.ThreadTS)
	}
	s := 0
	if on {
		s = 1
	}
	ctx, cancel := b.writing()
	defer cancel()
	return logged(b.remote.do(ctx, "salvar", "PUT", audIC3, b.remote.conversation(conv, "")+"/rcmetadata/"+root, obj{"s": s, "mid": id}, nil))
}

// syncSaved brings what the viewer saved on other devices.
func (b *Bridge) syncSaved(ctx context.Context) {
	const page = 200
	p, err := b.remote.messages(ctx, b.remote.messagesURL(savedConv, "", page))
	if err != nil {
		log.Printf("teams: salvos: %v", err)
		return
	}
	all := map[[2]string]int64{}
	for _, raw := range p.messages {
		var a struct {
			Type string  `json:"activityType"`
			Sub  string  `json:"activitySubtype"`
			Conv string  `json:"sourceThreadId"`
			ID   flexStr `json:"sourceMessageId"`
			At   string  `json:"activityTimestamp"`
		}
		inner(raw.Properties["activity"], &a)
		ch, ok := b.idOf(a.Conv)
		ts, err := slackTS(string(a.ID))
		if a.Type != "savedMessage" || strings.EqualFold(a.Sub, "unSaved") || !ok || err != nil {
			continue
		}
		at, _ := time.Parse(time.RFC3339, a.At)
		if at.IsZero() {
			at = time.Now()
		}
		all[[2]string{ch, ts}] = at.Unix()
	}
	b.sess.World.SyncSaved(all, len(p.messages) >= page)
}

// Belongings brings what the window can do without at first: what is saved
// and scheduled, and the organisation's emoji.
func (b *Bridge) Belongings(ctx context.Context) {
	b.syncSaved(ctx)
	b.syncScheduled(ctx)
	if err := b.readCallLog(ctx); err != nil {
		log.Printf("teams: registro de chamadas: %v", err)
	}
	b.loadEmoji(ctx)
}
