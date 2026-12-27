package teams

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/listen"
	"github.com/some-du6e/clack/internal/slack"
)

// Transcripts of calls: made on this computer while the viewer has captions
// on, and kept here only, encrypted like the messages (archive.go), in a
// conversation nobody else sees.

const (
	callsUser = "U0TACKCALLS"
	callsConv = "D0TACKCALLS"
	callsKey  = "tack:calls" // in the archive

	callSum  = "tack_call_sum"
	callSave = "tack_call_save"
	callDrop = "tack_call_drop"

	callAgain = 2 * time.Minute // captions off and on within it: the same transcript
	callChunk = 2800            // of a message's text
)

type spoken struct {
	ID   string `json:"id,omitempty"` // while it may still change
	At   int64  `json:"at"`           // ms
	Who  string `json:"who"`
	Text string `json:"text"`
}

// call is one call's transcript.
type call struct {
	ID    string   `json:"id"` // when it began, in ms
	Conv  string   `json:"conv"`
	Title string   `json:"title"`
	End   int64    `json:"end"`             // ms; 0 while it goes on
	Teams bool     `json:"teams,omitempty"` // Teams made it, of a recording
	Lines []spoken `json:"lines"`
}

func (c *call) start() time.Time {
	n, _ := strconv.ParseInt(c.ID, 10, 64)
	if c.Teams && len(c.Lines) > 0 { // its ID is the recording's
		n = c.Lines[0].At
	}
	return time.UnixMilli(n)
}

func (c *call) length() time.Duration {
	end := time.Now()
	if c.End != 0 {
		end = time.UnixMilli(c.End)
	}
	return end.Sub(c.start())
}

type records struct {
	mu    sync.Mutex
	all   []*call           // oldest first
	cards map[string]string // call -> its message
	shown bool              // the conversation is there
	dir   string            // where Save writes; "" is Downloads
}

func (b *Bridge) callsPeople() (slack.User, slack.Conversation) {
	name := say("Calls", "Ligações")
	u := slack.User{ID: callsUser, TeamID: demo.TeamID, Name: "calls", RealName: name, IsBot: true, Presence: "active", Updated: time.Now().Unix(),
		Profile: slack.Profile{RealName: name, DisplayName: name, FirstName: name, Title: say("Transcripts of your calls. Only you see this conversation", "Transcrições das suas ligações. Só você vê esta conversa"), APIAppID: "A0TACKCALLS", BotID: "B0TACKCALLS", Team: demo.TeamID, Fields: json.RawMessage(`{}`)}}
	b.setAvatar(&u)
	return u, slack.Conversation{ID: callsConv, IsIM: true, User: callsUser, IsOpen: true, ContextTeamID: demo.TeamID, Created: time.Now().Unix()}
}

// addApp shows a conversation of this app's own that wasn't there.
func (b *Bridge) addApp(u slack.User, c slack.Conversation, read string) {
	b.umu.Lock()
	b.users[u.ID] = User{Name: u.RealName}
	b.umu.Unlock()
	b.sess.World.PutUser(u)
	b.sess.World.AddConv(c, read)
	b.sess.World.SetSections(b.sections())
}

func (b *Bridge) showCalls(read string) {
	k := &b.records
	k.mu.Lock()
	was := k.shown
	k.shown = true
	k.mu.Unlock()
	if !was {
		u, c := b.callsPeople()
		b.addApp(u, c, read)
	}
}

// restoreCalls brings back the transcripts kept here.
func (b *Bridge) restoreCalls() {
	var old []*call
	for _, m := range b.callStore.read(callsKey) {
		c := &call{}
		if json.Unmarshal([]byte(m.Content), c) == nil && c.End != 0 {
			old = append(old, c)
		}
	}
	if len(old) == 0 {
		return
	}
	slices.SortFunc(old, func(x, y *call) int { return cmp.Compare(x.End, y.End) })
	k := &b.records
	k.mu.Lock()
	k.all = append(old, k.all...)
	k.mu.Unlock()
	last, _ := slackTS(strconv.FormatInt(old[len(old)-1].End+999, 10))
	b.showCalls(last)
	for _, c := range old {
		ts, err := slackTS(strconv.FormatInt(c.End, 10))
		if err != nil {
			continue
		}
		b.sess.World.Sync(callsConv, b.callMessage(c, ts))
		b.callText(c, ts, func(m slack.Message, i int) {
			m.TS, _ = slackTS(strconv.FormatInt(c.End+int64(i)+1, 10))
			b.sess.World.Sync(callsConv, m)
		})
		b.sess.World.MarkRead(callsConv, last)
		k.mu.Lock()
		k.card(c.ID, ts)
		k.mu.Unlock()
	}
}

func (k *records) card(id, ts string) {
	if k.cards == nil {
		k.cards = map[string]string{}
	}
	k.cards[id] = ts
}

// keepCalls writes the transcripts: called with records.mu held.
func (b *Bridge) keepCalls() {
	var raws []rawMessage
	for _, c := range b.records.all {
		if c.End == 0 {
			continue
		}
		raw, err := json.Marshal(c)
		if err != nil {
			continue
		}
		raws = append(raws, rawMessage{ID: c.ID, Content: string(raw)})
	}
	b.callStore.replace(callsKey, raws)
}

// ---- during the call ----

type callEar struct {
	b *Bridge
	c *call
	l *listen.Listener
	o sync.Once
}

func (e *callEar) Mine(pcm []int16)   { e.l.Mine(pcm) }
func (e *callEar) Theirs(pcm []int16) { e.l.Theirs(pcm) }
func (e *callEar) Close() {
	e.o.Do(func() {
		e.l.Close()
		e.b.callEnded(e.c)
	})
}

// Hear transcribes the call in ch while the viewer wants it.
func (b *Bridge) Hear(ch string, hear func(huddle.Heard) string) (huddle.Listener, error) {
	c := b.callBegan(ch)
	other := callsUser
	if strings.HasPrefix(ch, "D") { // one person: it is them
		b.umu.RLock()
		if who := b.members[ch]; len(who) > 0 {
			for _, id := range who {
				if id != demo.SelfID {
					other = id
				}
			}
		}
		b.umu.RUnlock()
	}
	if other == callsUser { // several in one sound: nobody in particular
		b.sess.World.PutUser(b.others())
		other = othersUser
	}
	names := map[bool]string{true: b.nameOf(demo.SelfID), false: say("Others", "Outros")}
	if other != othersUser {
		names[false] = b.nameOf(other)
	}
	prefix := strconv.FormatInt(time.Now().UnixMilli(), 36) + "/"
	begun := make(chan error, 1)
	tell := func(err error) {
		select {
		case begun <- err:
		default:
		}
	}
	l, err := listen.Start(b.listener(), b.CallLanguage(), listen.Events{
		Ready: func() { tell(nil) },
		Failed: func(err error) {
			log.Printf("teams: transcrição: %v", err)
			tell(err)
		},
		Line: func(x listen.Line) {
			who := demo.SelfID
			if !x.Mine {
				who = other
			}
			name := names[x.Mine]
			if who == othersUser { // the session may know which of them
				who = ""
			}
			h := huddle.Heard{ID: prefix + x.ID, User: who, Text: x.Text, Partial: !x.Final, Else: othersUser}
			if who = hear(h); h.User == "" && who != othersUser {
				name = b.nameOf(who)
			}
			b.callHeard(c, spoken{ID: h.ID, At: time.Now().UnixMilli(), Who: name, Text: x.Text}, x.Final)
		},
	})
	if err == nil {
		select {
		case err = <-begun:
		case <-time.After(8 * time.Second): // the language is still coming
		case <-b.ctx.Done():
			err = b.ctx.Err()
		}
		if err != nil {
			l.Close()
		}
	}
	if err != nil {
		b.callEnded(c)
		return nil, callWhy(err)
	}
	return &callEar{b: b, c: c, l: l}, nil
}

func callWhy(err error) error {
	switch {
	case errors.Is(err, listen.ErrSystem):
		return errors.New(say("Captions need a Mac with Apple silicon and macOS 26 or later", "As legendas precisam de um Mac com Apple silicon e macOS 26 ou mais novo"))
	case errors.Is(err, listen.ErrLanguage):
		return errors.New(say("There are no captions in this language yet. Choose another in Preferences › Tack", "Ainda não há legendas neste idioma. Escolha outro em Preferências › Tack"))
	}
	return errors.New(say("Couldn’t start the captions", "Não deu para ligar as legendas"))
}

const othersUser = "U0TACKOTHER"

func (b *Bridge) others() slack.User {
	name := say("Others", "Outros")
	u := slack.User{ID: othersUser, TeamID: demo.TeamID, Name: "others", RealName: name, IsBot: true, Updated: time.Now().Unix(),
		Profile: slack.Profile{RealName: name, DisplayName: name, FirstName: name, Team: demo.TeamID, Fields: json.RawMessage(`{}`)}}
	b.setAvatar(&u)
	return u
}

func (b *Bridge) listener() string {
	if b.ListenPath != "" {
		return b.ListenPath
	}
	return listen.Path()
}

func (b *Bridge) callBegan(ch string) *call {
	k := &b.records
	k.mu.Lock()
	defer k.mu.Unlock()
	if n := len(k.all); n > 0 {
		if c := k.all[n-1]; c.Conv == ch && !c.Teams && (c.End == 0 || time.Since(time.UnixMilli(c.End)) < callAgain) {
			c.End = 0
			return c
		}
	}
	c := &call{ID: strconv.FormatInt(time.Now().UnixMilli(), 10), Conv: ch, Title: b.title(ch)}
	k.all = append(k.all, c)
	return c
}

func (b *Bridge) callHeard(c *call, s spoken, final bool) {
	b.records.mu.Lock()
	defer b.records.mu.Unlock()
	i := slices.IndexFunc(c.Lines, func(o spoken) bool { return o.ID == s.ID })
	if i >= 0 {
		s.At = c.Lines[i].At // when it began to be said
		c.Lines[i] = s
	} else {
		i = len(c.Lines)
		c.Lines = append(c.Lines, s)
	}
	if final {
		c.Lines[i].ID = ""
	}
}

func (b *Bridge) callEnded(c *call) {
	k := &b.records
	k.mu.Lock()
	c.End = time.Now().UnixMilli()
	for i := range c.Lines {
		c.Lines[i].ID = ""
	}
	if len(c.Lines) == 0 {
		k.all = slices.DeleteFunc(k.all, func(o *call) bool { return o == c })
		k.mu.Unlock()
		return
	}
	old := k.cards[c.ID]
	delete(k.cards, c.ID)
	b.keepCalls()
	k.mu.Unlock()
	b.callStore.Flush()
	if old != "" { // captions were turned off and on: one card, whole
		b.removeCard(old)
	}
	b.postCall(c)
}

// postCall shows a transcript as news.
func (b *Bridge) postCall(c *call) {
	b.showCalls("")
	k, w := &b.records, b.sess.World
	ts := w.Receive(callsConv, b.callMessage(c, ""))
	k.mu.Lock()
	k.card(c.ID, ts)
	k.mu.Unlock()
	b.callText(c, ts, func(m slack.Message, _ int) { w.Receive(callsConv, m) })
}

func (b *Bridge) removeCard(ts string) {
	w := b.sess.World
	for _, m := range slices.Backward(w.ThreadOf(callsConv, ts)) {
		w.Remove(callsConv, m.TS)
	}
	w.Remove(callsConv, ts)
}

// ---- the card ----

func (b *Bridge) callMessage(c *call, ts string) slack.Message {
	b.records.mu.Lock()
	words := 0
	for _, l := range c.Lines {
		words += len(strings.Fields(l.Text))
	}
	head := fmt.Sprintf(say("*Call: %s*\n%s, %s · %d words", "*Ligação: %s*\n%s, %s · %d palavras"), slackText(c.Title), c.start().Format("02/01 15:04"), minutes(c.length()), words)
	b.records.mu.Unlock()
	button := func(action, text, style string) obj {
		o := obj{"type": "button", "action_id": action, "value": c.ID, "text": obj{"type": "plain_text", "text": text}}
		if style != "" {
			o["style"] = style
		}
		return o
	}
	drop := button(callDrop, say("Delete", "Apagar"), "danger")
	drop["confirm"] = obj{"title": obj{"type": "plain_text", "text": say("Delete this transcript?", "Apagar esta transcrição?")},
		"text":    obj{"type": "plain_text", "text": say("It is only on this computer: there is no copy.", "Ela só existe neste computador: não há cópia.")},
		"confirm": obj{"type": "plain_text", "text": say("Delete", "Apagar")}, "deny": obj{"type": "plain_text", "text": say("Cancel", "Cancelar")}, "style": "danger"}
	raw, _ := json.Marshal([]any{section(head),
		obj{"type": "context", "elements": []any{obj{"type": "mrkdwn", "text": b.callsStay(c)}}},
		obj{"type": "actions", "block_id": "k" + c.ID, "elements": []any{
			button(callSum, say("Summarize with Claude", "Resumir com o Claude"), "primary"), button(callSave, say("Save as text", "Salvar como texto"), ""), drop}}})
	return slack.Message{Type: "message", TS: ts, User: callsUser, BotID: "B0TACKCALLS", AppID: "A0TACKCALLS", Text: say("Transcript of the call: ", "Transcrição da ligação: ") + slackText(c.Title), Blocks: raw}
}

func (b *Bridge) callsStay(c *call) string {
	if c.Teams {
		return say("The transcript is in the thread. Teams made it, and this copy stays on this computer.", "A transcrição está na thread. Foi feita pelo Teams, e esta cópia fica neste computador.")
	}
	if b.callStore == nil {
		return say("The transcript is in the thread. It was made on this computer and goes when Tack closes.", "A transcrição está na thread. Foi feita neste computador e some quando o Tack fechar.")
	}
	return say("The transcript is in the thread. It was made on this computer and stays here.", "A transcrição está na thread. Foi feita neste computador e fica só aqui.")
}

func minutes(d time.Duration) string {
	if d < time.Minute {
		return strconv.Itoa(int(d.Seconds())) + " s"
	}
	return strconv.Itoa(int(d.Round(time.Minute).Minutes())) + " min"
}

// text is the transcript to read, a paragraph per turn.
func (c *call) text(bold string) []string {
	var out []string
	who := ""
	for _, l := range c.Lines {
		if t := strings.TrimSpace(l.Text); t != "" {
			if l.Who == who {
				out[len(out)-1] += " " + t
				continue
			}
			who = l.Who
			out = append(out, bold+who+bold+" ("+time.UnixMilli(l.At).Format("15:04:05")+"): "+t)
		}
	}
	return out
}

func (b *Bridge) callText(c *call, ts string, post func(slack.Message, int)) {
	b.records.mu.Lock()
	turns := c.text("*")
	b.records.mu.Unlock()
	var page strings.Builder
	n := 0
	flush := func() {
		if page.Len() > 0 {
			post(slack.Message{Type: "message", User: callsUser, BotID: "B0TACKCALLS", AppID: "A0TACKCALLS", ThreadTS: ts, Text: page.String()}, n)
			page.Reset()
			n++
		}
	}
	for _, t := range turns {
		for _, part := range pieces(slackText(t), callChunk) {
			if page.Len()+len(part) > callChunk {
				flush()
			}
			if page.Len() > 0 {
				page.WriteString("\n")
			}
			page.WriteString(part)
		}
	}
	flush()
}

// pieces cuts s at spaces into parts of at most n bytes.
func pieces(s string, n int) []string {
	var out []string
	for len(s) > n {
		i := strings.LastIndexByte(s[:n], ' ')
		if i <= 0 {
			i = n
			for i > 1 && s[i]&0xC0 == 0x80 {
				i--
			}
		}
		out, s = append(out, s[:i]), strings.TrimLeft(s[i:], " ")
	}
	return append(out, s)
}

func (b *Bridge) callOf(id string) *call {
	b.records.mu.Lock()
	defer b.records.mu.Unlock()
	for _, c := range b.records.all {
		if c.ID == id {
			return c
		}
	}
	return nil
}

func (b *Bridge) callClicked(action, id string) {
	c := b.callOf(id)
	if c == nil {
		return
	}
	k := &b.records
	switch action {
	case callDrop:
		k.mu.Lock()
		ts := k.cards[id]
		delete(k.cards, id)
		k.all = slices.DeleteFunc(k.all, func(o *call) bool { return o == c })
		b.keepCalls()
		k.mu.Unlock()
		b.callStore.Flush()
		b.removeCard(ts)
	case callSave:
		path, err := b.saveCall(c)
		text := say("Saved in ", "Salva em ") + slackText(path)
		if err != nil {
			log.Printf("teams: transcrição: %v", err)
			text = say("Couldn’t save the file.", "Não deu para salvar o arquivo.")
		}
		b.callSay(id, text)
	case callSum:
		if _, err := claudePath(); err != nil {
			b.callSay(id, err.Error())
			return
		}
		if err := b.SetClaude(true); err != nil {
			b.callSay(id, err.Error())
			return
		}
		b.callSay(id, say("The summary is on its way, in the conversation with Claude.", "O resumo está a caminho, na conversa com o Claude."))
		go b.ask(fmt.Sprintf(say("Summarize the call %q (id %s): what was decided, what each person is to do and what is still open. Read it with read_call. Say so if the transcript is unclear.",
			"Resuma a ligação %q (id %s): o que foi decidido, o que cada pessoa ficou de fazer e o que ainda está em aberto. Leia com read_call. Avise se a transcrição não estiver clara."), c.Title, c.ID))
	}
}

// callSay answers under a transcript's card, while it is there: a click on
// Delete may have come right after the one that says this.
func (b *Bridge) callSay(id, text string) {
	b.records.mu.Lock()
	defer b.records.mu.Unlock()
	ts := b.records.cards[id]
	if ts == "" {
		return
	}
	b.sess.World.Receive(callsConv, slack.Message{User: callsUser, BotID: "B0TACKCALLS", AppID: "A0TACKCALLS", ThreadTS: ts, Text: text})
}

func (b *Bridge) saveCall(c *call) (string, error) {
	b.records.mu.Lock()
	dir := b.records.dir
	title := c.Title
	text := title + "\n" + c.start().Format("02/01/2006 15:04") + "\n\n" + strings.Join(c.text(""), "\n\n") + "\n"
	b.records.mu.Unlock()
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, "Downloads")
	}
	name := strings.Map(func(r rune) rune {
		if r < ' ' || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '-'
		}
		return r
	}, say("Call ", "Ligação ")+title)
	if r := []rune(name); len(r) > 80 {
		name = string(r[:80])
	}
	name += c.start().Format(" 2006-01-02 15h04")
	for i := 1; ; i++ {
		path := filepath.Join(dir, name+".txt")
		if i > 1 {
			path = filepath.Join(dir, fmt.Sprintf("%s (%d).txt", name, i))
		}
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) && i < 100 {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.WriteString(text)
		return path, errors.Join(err, f.Close())
	}
}

// ---- for agents ----

func (b *Bridge) listCalls() string {
	b.records.mu.Lock()
	defer b.records.mu.Unlock()
	var t strings.Builder
	for _, c := range slices.Backward(b.records.all) {
		state := minutes(c.length())
		if c.End == 0 {
			state = "acontecendo agora"
		}
		fmt.Fprintf(&t, "%s\t%s\t%s\t%s\n", c.ID, c.Title, c.start().Format("2006-01-02 15:04"), state)
	}
	if t.Len() == 0 {
		return "nenhuma ligação transcrita"
	}
	return t.String()
}

// readCall is a transcript, the latest when id is "".
func (b *Bridge) readCall(id string) (string, error) {
	b.records.mu.Lock()
	defer b.records.mu.Unlock()
	for _, c := range slices.Backward(b.records.all) {
		if id != "" && c.ID != id {
			continue
		}
		state := "terminou"
		if c.End == 0 {
			state = "acontecendo agora; o fim do texto é o que acabou de ser dito"
		}
		return "Ligação: " + c.Title + " (" + c.start().Format("2006-01-02 15:04") + ", " + state + ")\nTranscrição automática: nomes e termos podem estar errados.\n\n" + strings.Join(c.text(""), "\n"), nil
	}
	return "", errors.New("não há transcrição dessa ligação: ela só existe quando a pessoa liga as legendas")
}

// ---- its language ----

const callLanguagePref = "tack_call_language"

// CallLanguage is what is spoken in calls: what the viewer chose, else the
// system's language.
func (b *Bridge) CallLanguage() string {
	if v, _ := b.sess.World.Pref(callLanguagePref).(string); v != "" {
		return v
	}
	if l := systemLanguage(); l != "" {
		return l
	}
	return "en-US"
}

func (b *Bridge) SetCallLanguage(l string) {
	b.sess.World.SetPrefs(map[string]any{callLanguagePref: l})
}
