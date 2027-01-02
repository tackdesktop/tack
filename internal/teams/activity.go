package teams

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"html"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	vclip "github.com/some-du6e/clack/internal/clip"
	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/slack"
)

// notesID is the viewer's chat with themselves.
const notesID = "48:notes"

// flexStr is text the services sometimes send as a number.
type flexStr string

func (s *flexStr) UnmarshalJSON(b []byte) error {
	var t string
	if json.Unmarshal(b, &t) == nil {
		*s = flexStr(t)
	} else if string(b) != "null" {
		*s = flexStr(b)
	}
	return nil
}

// Catchup fills the Activity view with what Teams' own feed has: mentions,
// replies and reactions from before the start.
func (b *Bridge) Catchup(ctx context.Context) {
	p, err := b.remote.messages(ctx, b.remote.messagesURL(feedConv, "", 60))
	if err != nil {
		log.Printf("teams: atividade: %v", err)
		return
	}
	allRead, err := b.remote.feedBookmark(ctx)
	if err != nil { // what is read shows as new, no more
		log.Printf("teams: atividade: %v", err)
	}
	defer b.sess.World.TellBadges()
	left := 30 // requests this may make
	for _, raw := range p.messages {
		var a struct {
			Type   string  `json:"activityType"`
			Sub    string  `json:"activitySubtype"`
			Conv   string  `json:"sourceThreadId"`
			ID     flexStr `json:"sourceMessageId"`
			Root   flexStr `json:"sourceReplyChainId"`
			Who    string  `json:"sourceUserId"`
			WhoIs  string  `json:"sourceUserImDisplayName"`
			Read   flexStr `json:"-"`
			Header string  `json:"-"`
		}
		inner(raw.Properties["activity"], &a)
		var read flexStr
		_ = json.Unmarshal(raw.Properties["isread"], &read)
		kind, reaction := "", ""
		low := strings.ToLower(a.Type)
		switch {
		case strings.HasPrefix(low, "reaction"), strings.HasPrefix(low, "like"):
			kind = "message_reaction"
			if reaction, _ = b.reactionName(a.Sub); reaction == "" {
				reaction = "+1"
			}
		case strings.HasPrefix(low, "mention"):
			kind = "at_user"
			if a.Sub != "" && !strings.EqualFold(a.Sub, "person") {
				kind = "at_channel"
			}
		case strings.HasPrefix(low, "reply"):
			kind = "thread_v2"
		}
		ch, ok := b.idOf(a.Conv)
		ts, err := slackTS(string(a.ID))
		if kind == "" || !ok || err != nil {
			continue
		}
		thread := ""
		if strings.HasPrefix(ch, "C") && a.Root != "" && a.Root != "0" {
			if r, err := slackTS(string(a.Root)); err == nil && r != ts {
				thread = r
			}
		}
		w := b.sess.World
		if !w.Has(ch, ts) {
			if left--; left < 0 || ctx.Err() != nil {
				return
			}
			root := string(a.Root)
			if thread == "" {
				root = string(a.ID)
			}
			if strings.HasPrefix(ch, "C") {
				err = b.readThread(ch, a.Conv, root, nil)
			} else {
				_, err = b.load(ch, false)
			}
			if err != nil || !w.Has(ch, ts) {
				continue
			}
		}
		b.meet(mriOf(a.Who), a.WhoIs)
		w.AddActivity(kind, ch, ts, thread, b.userID(mriOf(a.Who)), reaction, raw.ID, !strings.EqualFold(string(read), "true") && !raw.by(allRead))
	}
}

const feedConv = "48:notifications"

// by reports whether m was there as it is now at ms.
func (m rawMessage) by(ms int64) bool {
	at := int64(m.Version)
	if at == 0 {
		at, _ = strconv.ParseInt(m.ID, 10, 64)
	}
	return at > 0 && at <= ms
}

// feedBookmark is when the viewer last marked all of Teams' feed read.
func (r *Remote) feedBookmark(ctx context.Context) (int64, error) {
	var c struct {
		Properties struct {
			Bookmark string `json:"consumptionHorizonBookmark"`
		} `json:"properties"`
	}
	if err := r.do(ctx, "atividade lida", http.MethodGet, audIC3, r.conversation(feedConv, "")+"?view=msnp24Equivalent", nil, &c); err != nil {
		return 0, err
	}
	for _, part := range strings.SplitN(c.Properties.Bookmark, ";", 3) { // a message, or else a moment
		if at, _ := strconv.ParseInt(strings.TrimSpace(part), 10, 64); at > 0 {
			return at, nil
		}
	}
	return 0, nil
}

// activityRead tells Teams which items of its feed were read here.
func (b *Bridge) activityRead(ids []string) {
	for _, id := range ids {
		ctx, cancel := b.writing()
		err := b.remote.do(ctx, "atividade lida", http.MethodPut, audIC3, b.remote.conversation(feedConv, "")+"/messages/"+url.PathEscape(id)+"/properties?name=isread", obj{"isread": "true"}, nil)
		cancel()
		if err != nil { // it stays read here
			log.Printf("teams: %v", err)
			return
		}
	}
}

// ---- search ----

// Search asks Teams for messages, which reaches what was never loaded here.
func (b *Bridge) Search(a demo.Ask) []demo.Found {
	q, ok := b.searchText(a)
	if !ok {
		return []demo.Found{}
	}
	ctx, cancel := context.WithTimeout(b.ctx, 15*time.Second)
	defer cancel()
	hits, err := b.remote.search(ctx, q, a.Text, 0)
	if err != nil {
		log.Printf("teams: %v", err)
		return nil
	}
	if len(hits) >= hitsPerPage { // there is more: all of it at once
		more := make([][]hit, hitPages-1)
		var wg sync.WaitGroup
		for i := range more {
			wg.Add(1)
			go func() {
				defer wg.Done()
				h, err := b.remote.search(ctx, q, a.Text, (i+1)*hitsPerPage)
				if err != nil { // what came shows
					log.Printf("teams: %v", err)
				}
				more[i] = h
			}()
		}
		wg.Wait()
		all, seen := []hit{}, map[string]bool{}
		for _, h := range slices.Concat(append([][]hit{hits}, more...)...) {
			if k := h.Conv + "/" + h.ID; !seen[k] {
				seen[k] = true
				all = append(all, h)
			}
		}
		hits = all
	}
	out := []demo.Found{} // nil says it failed
	for _, h := range hits {
		ch, ok := b.idOf(h.Conv)
		ts, err := slackTS(h.ID)
		if !ok || err != nil {
			continue
		}
		b.meet(h.Sender, h.Name)
		m := slack.Message{Type: "message", TS: ts, User: b.userID(h.Sender), Text: escape(h.Text)}
		if h.Root != "" && h.Root != h.ID && strings.HasPrefix(ch, "C") {
			m.ThreadTS, _ = slackTS(h.Root)
		}
		out = append(out, demo.Found{Channel: ch, Message: m})
	}
	return out
}

const hitsPerPage, hitPages = 40, 5

// searchText is a query in the words of Teams' search. ok is false when it
// asks for a conversation or a person that isn't there.
func (b *Bridge) searchText(a demo.Ask) (q string, ok bool) {
	var all []string
	any := func(field string, ids []string, of func(string) string) bool {
		var one []string
		for _, id := range ids {
			if v := of(id); v != "" {
				one = append(one, field+":"+v)
			}
		}
		if len(one) > 0 {
			all = append(all, "("+strings.Join(one, " OR ")+")")
		}
		return len(one) > 0 || len(ids) == 0
	}
	if !any("clientthreadid", a.In, func(ch string) string { conv, _ := b.convOf(ch); return conv }) ||
		!any("Extension_SkypeSpaces_ConversationPost_Extension_FromSkypeInternalId_String", a.From, func(id string) string { u, _ := b.who(id); return u.MRI }) {
		return "", false
	}
	const day = "2006-01-02T15:04:05.000Z"
	if !a.Since.IsZero() {
		all = append(all, "sent >= "+a.Since.UTC().Format(day))
	}
	if !a.Until.IsZero() {
		all = append(all, "sent < "+a.Until.UTC().Format(day))
	}
	if len(all) == 0 {
		return a.Text, true
	}
	if a.Text != "" {
		all = append(all, a.Text)
	}
	return strings.Join(all, " AND "), true
}

func uuid() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

type hit struct{ Conv, ID, Root, Sender, Name, Text string }

var searchTag = regexp.MustCompile(`</?c\d+>|<ddd/>`)

func (r *Remote) search(ctx context.Context, query, text string, from int) ([]hit, error) {
	session, one := uuid(), uuid()
	q := obj{"queryString": query, "displayQueryString": text}
	id := obj{"x-client-version": "1", "X-ClientType": "MicrosoftTeams", "X-ClientScenario": "TeamsSearch",
		"x-anchormailbox": "Oid:" + r.me.OID + "@" + r.me.Tenant, "x-routingparameter-sessionkey": "OID:" + r.me.OID + "@" + r.me.Tenant,
		"client-request-id": uuid(), "client-session-id": session}
	const field = "Extension_SkypeSpaces_ConversationPost_Extension_"
	body := obj{
		"EntityRequests": []any{obj{"entityType": "Message", "contentSources": []string{"Teams"}, "propertySet": "Optimized",
			"fields": []string{field + "FromSkypeInternalId_String", field + "ParentMessageId_String"}, "query": q, "from": from, "size": hitsPerPage}},
		"QueryAlterationOptions": obj{"EnableAlteration": true, "EnableSuggestion": true, "SupportedRecourseDisplayTypes": []string{"Suggestion"}},
		"cvid":                   session, "logicalId": one,
		"scenario": obj{"Name": "powerbar", "Dimensions": []any{obj{"DimensionName": "QueryType", "DimensionValue": "Messages"},
			obj{"DimensionName": "FormFactor", "DimensionValue": "general.web.reactSearch"}}},
		"timezone": localZone(),
	}
	var res struct {
		EntitySets []struct {
			ResultSets []struct {
				Results []struct {
					Summary string `json:"HitHighlightedSummary"`
					Source  struct {
						Conv    string  `json:"ClientThreadId"`
						ID      flexStr `json:"InternetMessageId"`
						Client  string  `json:"ClientConversationId"`
						Root    flexStr `json:"ParentMessageId"`
						Preview string
						From    struct {
							MRI          string
							EmailAddress struct{ Name string }
						}
						Extensions map[string]any
					}
				}
			}
		}
	}
	if err := r.ask(ctx, request{what: "busca", method: "POST", aud: audSubstrate, url: searchURL, headers: id, body: body}, &res); err != nil {
		return nil, err
	}
	var out []hit
	for _, s := range res.EntitySets {
		for _, rs := range s.ResultSets {
			for _, x := range rs.Results {
				h := hit{Conv: x.Source.Conv, ID: string(x.Source.ID), Root: string(x.Source.Root), Sender: x.Source.From.MRI, Name: x.Source.From.EmailAddress.Name, Text: x.Source.Preview}
				if h.Sender == "" {
					h.Sender, _ = x.Source.Extensions["SkypeSpaces_ConversationPost_Extension_FromSkypeInternalId"].(string)
				}
				if _, root, ok := strings.Cut(x.Source.Client, ";messageid="); ok && h.Root == "" {
					h.Root = root
				}
				if h.Text == "" {
					h.Text = x.Summary
				}
				h.Text = strings.TrimSpace(html.UnescapeString(searchTag.ReplaceAllString(h.Text, "")))
				out = append(out, h)
			}
		}
	}
	return out, nil
}

const (
	audSubstrate = "https://substrate.office.com"
	searchURL    = audSubstrate + "/searchservice/api/v2/query"
)

// ---- pasted pictures ----

// upload puts a picture on Teams' media service, readable by one
// conversation, and returns its address.
func (r *Remote) upload(ctx context.Context, conv, name string, data []byte) (string, error) {
	id, host, err := r.store(ctx, conv, "Inline", name, data)
	if err != nil {
		return "", err
	}
	src := "https://" + host + "/v1/objects/" + id + "/views/imgpsh_fullsize"
	if !allowedMedia(src) {
		return "", errNotHere
	}
	return src, nil
}

// store puts a picture on Teams' media service for reader, a conversation or a whole
// organisation, and returns its id there and the service's host.
func (r *Remote) store(ctx context.Context, reader, mode, name string, data []byte) (id, host string, err error) {
	base, err := url.Parse(r.media)
	if !r.write || err != nil || base.Scheme != "https" || !mediaHost(base.Hostname()) || (r.only != "" && reader != r.only) {
		return "", "", errNotHere
	}
	args, _ := json.Marshal(obj{"base": "https://" + base.Hostname() + "/v1/objects/", "reader": reader, "mode": mode, "name": name})
	expr := `(async () => {
		` + mediaToken() + `
		const args = ` + string(args) + `;
		const auth = {Authorization: 'skype_token ' + cache.token, 'x-ms-client-version': '1415/1.0.0.2018090100'};
		const made = await fetch(args.base, {method: 'POST', headers: {...auth, 'Content-Type': 'application/json', Accept: 'application/json'},
			body: JSON.stringify({type: 'pish/image', permissions: {[args.reader]: ['read']}, sharingMode: args.mode, filename: args.name})});
		if (!made.ok) return {results: [{status: made.status, body: null}]};
		const id = (await made.json()).id;
		const bytes = Uint8Array.from(atob('` + b64(data) + `'), (c) => c.charCodeAt(0));
		const put = await fetch(args.base + encodeURIComponent(id) + '/content/imgpsh', {method: 'PUT', body: bytes,
			headers: {...auth, 'Content-Type': 'application/octet-stream', 'Content-Range': 'bytes 0-' + (bytes.length - 1) + '/' + bytes.length}});
		return {results: [{status: put.status, body: {id}}]};
	})()`
	var res struct {
		ID string `json:"id"`
	}
	if err := r.runFor(ctx, sending(len(data)), "envio de imagem", expr, &res); err != nil {
		return "", "", err
	}
	if !mediaID.MatchString(res.ID) {
		return "", "", errNotHere
	}
	return res.ID, base.Hostname(), nil
}

var mediaID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// enclose uploads files for a message in conv: the pictures and the clips as what its text
// ends with, the documents as sendDocuments returns them.
func (b *Bridge) enclose(ctx context.Context, ch, conv string, files []demo.Upload) (pictures, documents string, err error) {
	var docs, pics []demo.Upload
	for _, f := range files {
		switch {
		case f.Own != nil: // of a scheduled message
			b.mu.Lock()
			own, ok := b.sentOn[f.Own.ID]
			b.mu.Unlock()
			if !ok {
				return "", "", errNotHere
			}
			pictures, documents = pictures+own.picture, joinFiles(documents, own.document)
		case len(f.Data) == 0:
			return "", "", errNotHere
		case f.Subtype == vclip.VideoSubtype:
			tag, err := b.sendClip(ctx, conv, f)
			if err != nil {
				if ctx.Err() != nil {
					return "", "", err
				}
				log.Printf("teams: clip: it goes as a document: %v", err)
				docs = append(docs, f)
				continue
			}
			pictures += tag
		case f.Width == 0 || len(f.Data) > 20<<20: // these live in OneDrive
			docs = append(docs, audioClip(ctx, f))
		default:
			pics = append(pics, f)
		}
	}
	if len(docs) > 0 {
		sent, err := b.sendDocuments(ctx, ch, conv, docs)
		if err != nil {
			return "", "", err
		}
		documents = joinFiles(documents, sent)
	}
	for _, f := range pics {
		src, err := b.remote.upload(ctx, conv, f.Name, f.Data)
		if err != nil {
			return "", "", err
		}
		w, h := f.Width, f.Height
		if w > 640 {
			w, h = 640, h*640/w
		}
		pictures += `<p><img src="` + html.EscapeString(src) + `" itemscope="" itemtype="http://schema.skype.com/AMSImage" width="` + strconv.Itoa(w) + `" height="` + strconv.Itoa(max(h, 1)) + `" alt="` + say("image", "imagem") + `"></p>`
	}
	return pictures, documents, nil
}

// joinFiles puts two messages' documents together.
func joinFiles(a, b string) string {
	if a == "" || b == "" {
		return a + b
	}
	return strings.TrimSuffix(a, "]") + "," + strings.TrimPrefix(b, "[")
}

// sending is for size bytes of files: ten minutes, and what they take on a slow connection,
// but less than the client waits (core.App.ShareLimit), which would take it for one that
// failed.
func (b *Bridge) sending(size int) (context.Context, context.CancelFunc) {
	return context.WithTimeout(b.ctx, min(55*time.Minute, 10*time.Minute+time.Duration(size>>16)*time.Second))
}

// Share sends pictures, with what was written along.
func (b *Bridge) Share(ch string, m slack.Message, files []demo.Upload) (string, []slack.File, error) {
	conv, ok := b.convOf(ch)
	if !ok {
		return "", nil, logged(errNotHere)
	}
	size := 0
	for _, f := range files {
		size += len(f.Data)
	}
	ctx, cancel := b.sending(size)
	defer cancel()
	conv, err := b.born(ctx, ch, conv)
	if err != nil {
		return "", nil, logged(err)
	}
	thread := ""
	if m.ThreadTS != "" && strings.HasPrefix(ch, "C") {
		thread = teamsID(m.ThreadTS)
	}
	said := []string{ch, m.ThreadTS, m.Text, string(m.Blocks)}
	for _, f := range files {
		h := sha256.Sum256(f.Data)
		said = append(said, f.Name, string(h[:]))
	}
	key, try, again := b.tryOf(said...)
	b.sess.World.SentAs(m.ClientMsgID, try)
	if again { // the last try may have arrived with only its answer lost
		release := b.hold(conv)
		id, err := b.remote.arrived(ctx, conv, thread, try, time.Time{})
		if err != nil || id == "" {
			release()
		}
		if err != nil {
			return "", nil, logged(err)
		}
		if id != "" {
			defer release()
			b.keepTry(key, "")
			ts, err := slackTS(id)
			var stored []slack.File
			if raw, err := b.remote.one(ctx, conv, id); logged(err) == nil {
				stored = b.withTexts(append(b.pictures(id, raw.Content), b.inline(ch, ts, filesOf(raw))...))
			}
			return ts, stored, err
		}
	}
	content := ""
	var ms []Mention
	if m.Text != "" || len(m.Blocks) > 0 {
		content, ms = b.toTeamsIn(ch, m.Blocks, m.Text)
	}
	content, attached, err := b.forwarded(ctx, conv, content)
	if err != nil {
		return "", nil, logged(err)
	}
	pics, docs, err := b.enclose(ctx, ch, conv, files)
	if err != nil {
		return "", nil, logged(err)
	}
	content, attached = content+pics, joinFiles(attached, docs)
	if m.ThreadTS != "" && thread == "" {
		content = b.quoted(ch, m.ThreadTS) + content
	}
	ctx = context.WithValue(ctx, linksKey{}, b.links(ctx, content))
	defer b.hold(conv)() // not before: what comes in the meantime is shown while the files go
	b.doubting(try, m.ClientMsgID, true)
	id, err := b.remote.sendWith(ctx, conv, thread, content, b.nameOf(demo.SelfID), ms, attached, try)
	b.doubting(try, m.ClientMsgID, unsure(err))
	if unsure(err) {
		b.keepTry(key, try)
	} else {
		b.keepTry(key, "")
	}
	if err != nil {
		return "", nil, logged(err)
	}
	ts, err := slackTS(id)
	stored := b.pictures(id, content)
	if attached != "" {
		raw, _ := json.Marshal(attached)
		stored = append(stored, b.inline(ch, ts, filesOf(rawMessage{ID: id, Properties: map[string]json.RawMessage{"files": raw}}))...)
	}
	return ts, b.withTexts(stored), err
}
