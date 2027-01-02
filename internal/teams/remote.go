package teams

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log"
	"maps"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/some-du6e/clack/internal/slack"
	rustyteams "github.com/some-du6e/clack/third_party/rusty-teams"
)

// Remote reads the viewer's Teams. Every request runs inside the signed-in
// Teams page (Browser), so the tokens stay in the browser, and allowed lets
// through nothing but reads.
type Remote struct {
	pace  pace
	files pace // SharePoint's: a slow one holds no conversation back
	// answered is when Teams last did, in nanoseconds
	answered atomic.Int64
	page     interface {
		eval(ctx context.Context, expr string, out any) error
	}
	mt, csa, chat, ups, media string // the tenant's regional services
	fabric                    string
	gate                      chan struct{} // closed when the sign-in is confirmed; nil when it was from the start
	me                        account
	trouter, registrar        string // the realtime socket's services

	// write lets the viewer's own messages, edits and reactions through;
	// only, when set, limits them to one conversation (tests).
	write bool
	only  string

	renewMu sync.Mutex
	renewed map[string]*renewal // audience -> its last new token

	roamed atomic.Int32 // how many drafts Teams last said it keeps
}

type renewal struct {
	at   time.Time
	done chan struct{} // closed when the request that asked for it ended
}

// renew is what to do about a 401 for a request that began at begun: go again
// with a new token, once in a while, as some accounts are refused with any;
// or, when another request got one meanwhile, with that.
func (r *Remote) renew(ctx context.Context, aud string, begun time.Time) (again bool, mine *renewal) {
	r.renewMu.Lock()
	last := r.renewed[aud]
	if last != nil && !last.at.Before(begun) {
		r.renewMu.Unlock()
		select {
		case <-last.done:
			return true, nil
		case <-ctx.Done():
			return false, nil
		}
	}
	defer r.renewMu.Unlock()
	if last != nil && time.Since(last.at) < 5*time.Minute {
		return false, nil
	}
	if r.renewed == nil {
		r.renewed = map[string]*renewal{}
	}
	mine = &renewal{time.Now(), make(chan struct{})}
	r.renewed[aud] = mine
	return true, mine
}

// Token audiences.
const (
	audIC3    = "https://ic3.teams.office.com"
	audCSA    = "https://chatsvcagg.teams.microsoft.com"
	audSpaces = "https://api.spaces.skype.com"
	audGraph  = "https://graph.microsoft.com"
	audUPS    = "https://presence.teams.microsoft.com"
)

const authzPath = "/api/authsvc/v1.0/authz"

// allowed is the read-only rule: GETs of the three services, and the two
// POSTs that only read (the regions, people's names).
func allowed(method, raw string) bool {
	if raw == searchURL {
		return method == http.MethodPost
	}
	if allowedGraph(method, raw, false) || method == http.MethodGet && strings.HasPrefix(raw, calendarView) {
		return true
	}
	u, err := url.Parse(raw)
	if err == nil && allowedRecording(method, u) {
		return true
	}
	if err != nil || u.Scheme != "https" || u.User != nil || !teamsHost(u.Hostname()) || u.Port() != "" || strings.Contains(u.Path, "..") {
		return false
	}
	switch method {
	case http.MethodGet:
		for _, p := range []string{"/api/csa/", "/api/chatsvc/", "/api/mt/"} {
			if strings.HasPrefix(u.Path, p) {
				return true
			}
		}
	case http.MethodPost:
		return u.Path == authzPath || u.RawQuery == "" && translatePath.MatchString(u.EscapedPath()) || gifPath.MatchString(u.Path) || presencePath.MatchString(u.Path) || subscribePath.MatchString(u.Path) || u.RawQuery == "" && threadStates.MatchString(u.EscapedPath()) || (strings.HasPrefix(u.Path, "/api/mt/") && strings.HasSuffix(u.Path, "/beta/users/fetchShortProfile"))
	}
	return false
}

var presencePath = regexp.MustCompile(`^/ups/[a-z0-9-]+/v1/presence/getpresence/$`)

var errSignIn = errors.New("o Teams pede login")

// signInError is errSignIn with the sign-in service's reason.
type signInError struct{ code string }

func (e signInError) Error() string { return errSignIn.Error() + " (" + e.code + ")" }
func (e signInError) Unwrap() error { return errSignIn }

// ofSite reports whether it is about what was asked for, and not about who asks.
func (e signInError) ofSite() bool {
	switch e.code {
	case "invalid_resource", "invalid_scope", "unauthorized_client", "consent_required", "access_denied":
		return true
	}
	return false
}

var errOffline = errors.New("sem renovar a sessão do Teams agora")

// offlineError is errOffline with why. answered: the sign-in service was reached, and is in
// trouble.
type offlineError struct {
	code     string
	answered bool
}

func (e offlineError) Error() string { return errOffline.Error() + " (" + e.code + ")" }
func (e offlineError) Unwrap() error { return errOffline }

// offline reports whether the session wasn't renewed because the sign-in
// service couldn't be reached or was in trouble, as when the Mac wakes
// before its network.
func offline(refreshError string) bool {
	for _, s := range []string{"TypeError", "Failed to fetch", "NetworkError", "TimeoutError", "AbortError", "temporarily_unavailable", "HTTP 5", "HTTP 429", "HTTP 408"} {
		if strings.HasPrefix(refreshError, s) {
			return true
		}
	}
	return false
}

// statusError is an answer that isn't a 2xx. It never carries the body,
// which may quote messages.
type statusError struct {
	what   string
	status int
}

func (e statusError) Error() string { return fmt.Sprintf("Teams: %s respondeu %d", e.what, e.status) }

// Report is e for a report of the project's: what is a name in this code.
func (e statusError) Report() string { return fmt.Sprintf("%s: %d", e.what, e.status) }

// request is one request the page makes.
type request struct {
	what        string // for error messages: never an address or content
	method, aud string
	url         string
	headers     obj
	body        any
	binary      bool
	userToken   bool   // the page writes the viewer's token where the body says userToken
	keepTokens  bool   // the answer is a relay's user and password, which the sound needs
	pick        string // a JavaScript function that cuts the answer down in the page
}

func (r *Remote) do(ctx context.Context, what, method, aud, target string, body, out any) error {
	return r.ask(ctx, request{what: what, method: method, aud: aud, url: target, body: body}, out)
}

func (r *Remote) ask(ctx context.Context, q request, out any) error {
	if !allowed(q.method, q.url) && !(r.write && r.only == "" && allowedCall(q.method, q.url)) && !(q.binary && q.method == http.MethodGet && allowedMedia(q.url)) && !(r.write && (r.allowedWrite(q.method, q.url) || r.only == "" && allowedGraph(q.method, q.url, true))) {
		return fmt.Errorf("teams: %s de %s recusado", q.method, q.what)
	}
	headers := obj{"Accept": "application/json"}
	req := obj{"url": q.url, "method": q.method, "headers": headers}
	if q.binary {
		req["binary"], headers["Accept"] = true, "image/*"
	}
	if q.body != nil {
		raw, err := json.Marshal(q.body)
		if err != nil {
			return err
		}
		req["body"], headers["Content-Type"] = string(raw), "application/json"
	}
	for k, v := range q.headers {
		headers[k] = v
	}
	if q.userToken {
		req["bodyTokens"] = []any{obj{"placeholder": userToken, "resource": audSpaces, "scope": ".default"}}
	}
	begun := time.Now()
	err := r.fetch(ctx, q, req, false, out)
	if isStatus(err, http.StatusUnauthorized) { // refused before doing anything: a write too can go again
		if again, mine := r.renew(ctx, q.aud, begun); again {
			if mine != nil {
				defer close(mine.done)
			}
			err = r.fetch(ctx, q, req, mine != nil, out)
		}
	}
	return err
}

// fetch is ask with the request ready; fresh doesn't use the token at hand.
func (r *Remote) fetch(ctx context.Context, q request, req obj, fresh bool, out any) error {
	args, err := json.Marshal(obj{"requests": []any{req}, "resource": q.aud, "scope": ".default", "marginMs": 60000, "concurrency": 1,
		"maxBytes": 1 << 24, "forceRefresh": fresh, "nestedApp": nil, "tenant": nil, "expectedUser": nil})
	if err != nil {
		return err
	}
	pick := q.pick
	if pick == "" {
		pick = "(body) => body"
	}
	drop := "delete each.body.tokens; delete each.body.skypeToken;"
	if q.keepTokens {
		drop = "each.body = {relay: (each.body.tokens || []).slice(0, 1).map((t) => ({username: t.username, password: t.password}))};"
	}
	// authz answers with a token among the regions: it stays in the page
	expr := `(async () => {
		const answer = await (` + rustyteams.Fetch() + `)(` + string(args) + `);
		const pick = ` + pick + `;
		for (const each of answer.results || []) {
			if (!each.body || typeof each.body !== 'object') continue;
			` + drop + `
			if (each.status >= 200 && each.status < 300) each.body = pick(each.body);
		}
		return answer;
	})()`
	if q.method != http.MethodGet { // a write is never repeated on its own
		return r.run(ctx, q.what, expr, out)
	}
	if InStorage(q.aud) {
		return r.files.read(ctx, filesAtOnce, func() error { return r.run(ctx, q.what, expr, out) })
	}
	err = r.pace.read(ctx, readsAtOnce, func() error { return r.run(ctx, q.what, expr, out) })
	if err == nil {
		r.answered.Store(time.Now().UnixNano())
	}
	return err
}

// callLimit is how long anything that is asked may take.
const callLimit = 45 * time.Second

// sending is how long n bytes may take to go, at some 250 kbit/s.
func sending(n int) time.Duration { return callLimit + time.Duration(n>>15)*time.Second }

// run evaluates an expression that answers as fetch.js does.
func (r *Remote) run(ctx context.Context, what, expr string, out any) error {
	return r.runFor(ctx, callLimit, what, expr, out)
}

func (r *Remote) runFor(ctx context.Context, limit time.Duration, what, expr string, out any) error {
	if err := r.wait(ctx); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var res struct {
		NoToken      bool   `json:"noToken"`
		RefreshError string `json:"refreshError"`
		Results      []struct {
			Status int             `json:"status"`
			Body   json.RawMessage `json:"body"`
		} `json:"results"`
	}
	if err := r.page.eval(ctx, expr, &res); err != nil {
		return err
	}
	if res.NoToken || len(res.Results) == 0 {
		code, _, _ := strings.Cut(res.RefreshError, ":")
		if offline(res.RefreshError) { // the session may be fine: nobody could tell
			return offlineError{code, strings.HasPrefix(code, "HTTP ") || code == "temporarily_unavailable"}
		}
		return signInError{code}
	}
	a := res.Results[0]
	if a.Status < 200 || a.Status > 299 {
		return withReason(statusError{what, a.Status}, a.Body)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(a.Body, out); err != nil {
		return fmt.Errorf("teams: resposta de %s em formato inesperado: %w", what, err)
	}
	return nil
}

func isStatus(err error, status int) bool {
	var st statusError
	return errors.As(err, &st) && st.status == status
}

type blob struct{ Base64, ContentType string }

func (b blob) bytes() ([]byte, string, error) {
	data, err := base64.StdEncoding.DecodeString(b.Base64)
	return data, b.ContentType, err
}

// photo is a work account's photo.
func (r *Remote) photo(ctx context.Context, oid string) ([]byte, string, error) {
	var b blob
	err := r.ask(ctx, request{what: "foto", method: "GET", aud: audGraph, binary: true, url: "https://graph.microsoft.com/v1.0/users/" + oid + "/photos/240x240/$value"}, &b)
	if err != nil {
		return nil, "", err
	}
	return b.bytes()
}

// mediaToken is the script that has a media token in cache.token. It never
// leaves the page.
func mediaToken() string {
	args, _ := json.Marshal(obj{"requests": []any{obj{"url": "https://teams.cloud.microsoft" + authzPath, "method": "POST", "headers": obj{}}},
		"resource": audSpaces, "scope": ".default", "marginMs": 60000, "concurrency": 1, "maxBytes": 1 << 24, "forceRefresh": false, "nestedApp": nil, "tenant": nil, "expectedUser": nil})
	return `const cache = (window.__clackMedia ||= {});
		if (!cache.token || cache.expires < Date.now() + 60000) {
			const answer = await (` + rustyteams.Fetch() + `)(` + string(args) + `);
			const got = (answer.results || [])[0];
			if (!got) return {noToken: true, refreshError: answer.refreshError || ''};
			if (!got.body || !got.body.tokens) return {results: [{status: got.status === 200 ? 502 : got.status, body: null}]};
			cache.token = got.body.tokens.skypeToken;
			cache.expires = Date.now() + Number(got.body.tokens.expiresIn || 0) * 1000;
		}`
}

func b64(data []byte) string { return base64.StdEncoding.EncodeToString(data) }

// object is a picture on Teams' media service, which takes a token of its
// own: the page gets it and keeps it.
func (r *Remote) object(ctx context.Context, src string) ([]byte, string, error) {
	if !allowedMedia(src) && !allowedInfo(src) {
		return nil, "", errors.New("teams: endereço de imagem recusado")
	}
	at, _ := json.Marshal(src)
	expr := `(async () => {
		` + mediaToken() + `
		const response = await fetch(` + string(at) + `, {headers: {Authorization: 'skype_token ' + cache.token, 'x-ms-client-version': '1415/1.0.0.2018090100'}});
		if (response.status === 401) cache.token = '';
		if (!response.ok) return {results: [{status: response.status, body: null}]};
		const bytes = new Uint8Array(await response.arrayBuffer());
		if (bytes.length > 25e6) return {results: [{status: 413, body: null}]};
		let text = '';
		for (let i = 0; i < bytes.length; i += 0x8000) text += String.fromCharCode.apply(null, bytes.subarray(i, i + 0x8000));
		return {results: [{status: 200, body: {base64: btoa(text), contentType: response.headers.get('Content-Type') || ''}}]};
	})()`
	var b blob
	if err := r.run(ctx, "imagem", expr, &b); err != nil {
		return nil, "", err
	}
	return b.bytes()
}

type account struct{ OID, Tenant, Name, Email string }

// whoAmI reads the signed-in account from the page's own sign-in records.
func (r *Remote) whoAmI(ctx context.Context) (account, error) {
	expr := `(async () => {
		const unseal = (` + rustyteams.Unseal + `
		);
		const entries = [], sealed = [];
		for (let i = 0; i < localStorage.length; i++) {
			const key = localStorage.key(i);
			let entry;
			try { entry = JSON.parse(localStorage.getItem(key)); } catch (error) { continue; }
			if (!entry || typeof entry !== 'object') continue;
			if (entry.id && entry.nonce && entry.data) sealed.push([key, entry]); else entries.push([key, entry]);
		}
		entries.push(...await unseal(sealed, new Map()));
		let active = '';
		for (const [key, entry] of entries) if (key.endsWith('active-account-filters') && entry.homeAccountId) active = entry.homeAccountId;
		const accounts = entries.map(([, entry]) => entry).filter((entry) => entry.authorityType && entry.homeAccountId && entry.username);
		const mine = accounts.find((entry) => entry.homeAccountId === active) || accounts[0];
		return mine ? {OID: mine.homeAccountId.split('.')[0], Tenant: mine.homeAccountId.split('.')[1] || '', Name: mine.name || '', Email: mine.username} : {};
	})()`
	var a account
	if err := r.page.eval(ctx, expr, &a); err != nil {
		return a, err
	}
	if a.OID == "" {
		return a, errSignIn
	}
	r.me = a
	return a, nil
}

// connect finds the tenant's regions.
func (r *Remote) connect(ctx context.Context) error {
	var a struct {
		RegionGtms map[string]any `json:"regionGtms"`
	}
	if err := r.do(ctx, "authz", "POST", audSpaces, "https://teams.microsoft.com"+authzPath, nil, &a); err != nil {
		var st statusError
		if !errors.As(err, &st) && errors.Is(err, errSignIn) {
			return err
		}
		if err = r.do(ctx, "authz", "POST", audSpaces, "https://teams.cloud.microsoft"+authzPath, nil, &a); err != nil {
			return err
		}
	}
	r.setRegions(a.RegionGtms)
	return nil
}

var upsRe = regexp.MustCompile(`^https://teams\.cloud\.microsoft/ups/[a-z0-9-]+/?$`)

var regionRe = regexp.MustCompile(`^https://[^/]+(/api/(?:csa|chatsvc|mt)/[A-Za-z0-9/-]+)`)

func (r *Remote) setRegions(gtms map[string]any) {
	r.setLiveHosts(gtms)
	pick := func(service, fallback string, keys ...string) string {
		for _, k := range keys {
			v, _ := gtms[k].(string)
			m := regionRe.FindStringSubmatch(v)
			if m == nil || !strings.HasPrefix(m[1], "/api/"+service+"/") {
				continue
			}
			p := strings.TrimSuffix(m[1], "/")
			for _, tail := range []string{"/teams", "/api/v1", "/v1", "/beta"} {
				p = strings.TrimSuffix(p, tail)
			}
			return "https://teams.cloud.microsoft" + p
		}
		return "https://teams.cloud.microsoft/api/" + service + "/" + fallback
	}
	r.csa = pick("csa", "amer", "chatSvcAggAfd", "chatServiceAggregator", "csaAfd", "csa")
	r.chat = pick("chatsvc", "amer", "chatServiceAfd", "chatService")
	r.ups = "https://teams.cloud.microsoft/ups/amer"
	if v, _ := gtms["presenceUPS"].(string); upsRe.MatchString(v) {
		r.ups = strings.TrimSuffix(v, "/")
	}
	r.setFabric(gtms)
	r.media = ""
	for _, k := range []string{"amsV2", "ams"} {
		if v, _ := gtms[k].(string); r.media == "" {
			if u, err := url.Parse(v); err == nil && mediaHost(u.Hostname()) {
				r.media = v
			}
		}
	}
	r.mt = pick("mt", "amer", "middleTierAfd", "middleTier")
}

// ---- what the services answer ----

type rawChat struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	ChatType  string `json:"chatType"`
	Thread    string `json:"threadType"`
	OneOnOne  bool   `json:"isOneOnOne"`
	Hidden    bool   `json:"hidden"`
	IsRead    *bool  `json:"isRead"`
	Members   []struct{ MRI string }
	Last      rawMessage                                `json:"lastMessage"`
	Horizon   struct{ OriginalArrivalTime flexInt }     `json:"consumptionHorizon"`
	Meeting   *struct{ Subject, MeetingJoinURL string } `json:"meetingInformation"`
	Relations *struct{ InQuarantine bool }              `json:"relationshipState"`
	Created   rawTime                                   `json:"createdAt"`
	Joined    rawTime                                   `json:"lastJoinAt"`
	Gone      rawTime                                   `json:"lastLeaveAt"`
	Huddle    *rawUnderway                              `json:"activeMeetup"`
}

// chat is c as the bridge keeps it; ok is false for one that can't be shown.
func (c rawChat) chat(self string) (Chat, bool) {
	if strings.HasPrefix(c.ID, "48:") || c.ID == "" || (c.Relations != nil && c.Relations.InQuarantine) {
		return Chat{}, false
	}
	chat := Chat{ID: c.ID, Created: int64(c.Created), Topic: c.Title, Direct: c.OneOnOne, Meeting: strings.EqualFold(c.ChatType, "meeting") || strings.EqualFold(c.Thread, "meeting")}
	if chat.Topic == "" && c.Meeting != nil {
		chat.Topic = c.Meeting.Subject
	}
	if c.Meeting != nil && joinLink(c.Meeting.MeetingJoinURL) {
		chat.Join = c.Meeting.MeetingJoinURL
	}
	mine := false
	for _, m := range c.Members {
		mine = mine || m.MRI == self
		chat.Members = append(chat.Members, m.MRI)
	}
	if !mine {
		chat.Members = append(chat.Members, self)
		chat.Left = !chat.Direct && c.Gone > c.Joined
	}
	return chat, len(chat.Members) > 1 // else nobody else is left in it
}

// joinLink reports whether u is a meeting's address at Teams.
func joinLink(u string) bool {
	return strings.HasPrefix(u, "https://teams.microsoft.com/l/meetup-join/") || strings.HasPrefix(u, "https://teams.microsoft.com/meet/")
}

type rawTeam struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	IsArchived  bool   `json:"isArchived"`
	IsDeleted   bool   `json:"isDeleted"`
	Role        int    `json:"memberRole"` // 2 is an owner
	OnlyChannel bool   `json:"channelOnlyMember"`
	GeneralOn   *bool  `json:"isGeneralChannelFavorite"`
	Settings    struct {
		Create  bool `json:"createTopic"`
		Private bool `json:"isPrivateChannelCreationEnabled"`
		Update  bool `json:"updateTopic"`
		Delete  bool `json:"deleteTopic"`
	} `json:"teamSettings"`
	Site struct {
		Group string `json:"groupId"`
	} `json:"teamSiteInformation"`
	Channels []struct {
		ID          string                                `json:"id"`
		DisplayName string                                `json:"displayName"`
		Description string                                `json:"description"`
		Membership  string                                `json:"membershipType"`
		ChannelType int                                   `json:"channelType"`
		IsArchived  bool                                  `json:"isArchived"`
		IsDeleted   bool                                  `json:"isDeleted"`
		Substrate   string                                `json:"substrateGroupId"`
		Role        int                                   `json:"memberRole"` // as the team's
		IsGeneral   bool                                  `json:"isGeneral"`
		IsFavorite  *bool                                 `json:"isFavorite"`
		Notify      json.RawMessage                       `json:"channelNotificationSettings"`
		Followed    bool                                  `json:"isFollowed"`
		Created     rawTime                               `json:"creationTime"`
		Last        rawMessage                            `json:"lastMessage"`
		Horizon     struct{ OriginalArrivalTime flexInt } `json:"consumptionHorizon"`
		Tabs        []rawTab                              `json:"tabs"`
		Huddles     []rawUnderway                         `json:"activeMeetups"`
	} `json:"channels"`
}

// rawTime is a moment in seconds, sent as a date or as milliseconds; 0 when it
// isn't one.
type rawTime int64

func (t *rawTime) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if at, err := time.Parse(time.RFC3339, s); err == nil && at.Year() > 2000 {
		*t = rawTime(at.Unix())
	} else if ms, err := strconv.ParseFloat(s, 64); err == nil && ms > 1e12 {
		*t = rawTime(ms / 1000)
	}
	return nil
}

// flexInt is a number the services send as a number or as a string.
type flexInt int64

func (n *flexInt) UnmarshalJSON(b []byte) error {
	v, err := strconv.ParseFloat(strings.Trim(string(b), `"`), 64)
	if err == nil {
		*n = flexInt(v)
	}
	return nil // "" and null are 0
}

// rawMessage decodes both spellings: the chat service's (messagetype) and
// the aggregator's (messageType). encoding/json matches names regardless
// of case.
type rawMessage struct {
	ID               string                     `json:"id"`
	ClientID         string                     `json:"clientmessageid,omitempty"`
	From             string                     `json:"from"`
	ConversationLink string                     `json:"conversationLink"`
	MessageType      string                     `json:"messagetype"`
	Content          string                     `json:"content"`
	IMDisplayName    string                     `json:"imdisplayname"`
	DeleteTime       flexInt                    `json:"deletetime"`
	Version          flexInt                    `json:"version,omitempty"`
	RootMessageID    string                     `json:"rootMessageId"`
	ParentMessageID  string                     `json:"parentMessageId"`
	Properties       map[string]json.RawMessage `json:"properties"`
}

// inner decodes a property that is JSON, or JSON inside a string.
func inner(raw json.RawMessage, out any) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		raw = json.RawMessage(s)
	}
	_ = json.Unmarshal(raw, out)
}

// message is the raw message as the bridge reads it. deleted messages and
// system events the bridge doesn't show come back with ok false.
func (m rawMessage) message() (out Message, deleted, ok bool) {
	out = Message{ID: m.ID, From: m.From, ConversationLink: m.ConversationLink, MessageType: m.MessageType, Content: m.Content, IMDisplayName: m.IMDisplayName}
	root := m.RootMessageID
	if root == "" {
		root = m.ParentMessageID
	}
	if root != "" && root != "0" && root != m.ID && !strings.Contains(out.ConversationLink, ";messageid=") {
		out.ConversationLink += ";messageid=" + root
	}
	var del flexInt
	for _, k := range []string{"deletetime", "deletionTime", "deletiontime"} {
		if raw := m.Properties[k]; raw != nil && del == 0 {
			_ = json.Unmarshal(raw, &del)
		}
	}
	if m.DeleteTime != 0 || del != 0 {
		return out, true, false
	}
	p := &out.Properties
	_ = json.Unmarshal(m.Properties["subject"], &p.Subject)
	if out.Content, out.forwards = m.forwards(); len(out.forwards) > 0 { // the title is the first one's
		if f := &out.forwards[0]; f.Subject == "" {
			f.Subject = p.Subject
		}
		p.Subject = ""
	}
	var ms []struct {
		ItemID      flexInt `json:"itemid"`
		MRI         string  `json:"mri"`
		DisplayName string  `json:"displayName"`
		Kind        string  `json:"mentionType"`
	}
	inner(m.Properties["mentions"], &ms)
	if len(ms) > 0 {
		var clean []Mention
		for _, x := range ms {
			if x.Kind == "" {
				x.Kind = "person"
			}
			clean = append(clean, Mention{Type: mentionType, ItemID: int(x.ItemID), MRI: x.MRI, MentionType: x.Kind, DisplayName: x.DisplayName})
		}
		b, _ := json.Marshal(clean)
		p.Mentions = string(b)
	}
	inner(m.Properties["emotions"], &p.Emotions)
	var edited flexInt
	_ = json.Unmarshal(m.Properties["edittime"], &edited)
	p.EditTime = int64(edited)

	var other slack.Attachment
	switch {
	case m.MessageType == "RichText/Html", m.MessageType == "Text", m.MessageType == "RichText":
	case m.MessageType == markdownKind:
		if isHTML.MatchString(out.Content) {
			out.MessageType = "RichText/Html"
		}
	case unseen.MatchString(m.MessageType):
		return out, false, false
	case m.MessageType == "Event/Call":
		out.MessageType, out.Content = "ThreadActivity/CallStarted", "<p>📞 "+say("A huddle started", "Huddle iniciado")+"</p>"
		if n, ended := noteOf(m.Content); ended {
			out.call = &n
		}
	case m.MessageType == "RichText/Media_CallRecording":
		link, ok := recordingOf(m)
		if !ok {
			return out, false, false // still being recorded, or stored
		}
		out.MessageType, out.Content = "RichText/Html", `<p>🎥 <a href="`+html.EscapeString(link)+`">`+say("Meeting recording", "Gravação da reunião")+`</a></p>`
	case m.MessageType == "RichText/Media_CallTranscript":
		return out, false, false
	case strings.HasPrefix(m.MessageType, "ThreadActivity/"):
		if !m.activity(&out) {
			return out, false, false
		}
		return out, false, true
	case m.MessageType == "RichText/Media_Card":
		out.MessageType, out.Content = "RichText/Html", ""
	case strings.HasPrefix(m.MessageType, "RichText/Media_"):
		out.MessageType = "RichText/Html"
		out.Content, other = otherMedia(m)
	case strings.HasPrefix(m.MessageType, "RichText/"), m.MessageType == "Poll":
		out.MessageType = "RichText/Html"
		out.Content, other = otherKind(m)
	default:
		return out, false, false
	}
	out.Files = filesOf(m)
	if mail, rest, ok := m.email(); ok && out.MessageType == "RichText/Html" {
		p.Subject, out.Content = "", rest
		out.Files = append([]slack.File{mail}, out.Files...)
	}
	said, all := voices(m)
	out.Files = append(out.Files, said...)
	switch {
	case !all && other.Blocks == nil:
		var content string
		content, other = openInstead(m, say("🎤 Voice message", "🎤 Mensagem de voz"))
		out.Content += content
	case all && len(said) > 0 && other.Blocks != nil: // it plays here
		out.Content, other = "", slack.Attachment{}
	}
	at, by := m.pinned()
	out.pinned, out.pinnedBy = at/1000, by
	meeting, rest, meets := m.meeting(out.Content)
	if meets {
		p.Subject, out.Content = "", rest
	}
	if out.Attachments, out.acts, out.pics = cardsAndActs(m); len(out.Attachments) == 0 && (m.MessageType == "RichText/Media_Card" || m.Properties["cards"] != nil && strings.TrimSpace(tag.ReplaceAllString(out.Content, "")) == "" && len(out.Files) == 0 && other.Blocks == nil && !meets) {
		out.Content += tr("<p><em>[cartão de aplicativo: abra no Teams]</em></p>")
	}
	if out.pics == nil {
		out.pics = map[string]string{}
	}
	if title, picture, ok := m.banner(out.pics); ok {
		p.Title = title
		if picture.ImageURL != "" {
			out.Attachments = append(out.Attachments, picture)
		}
	}
	if meets {
		out.Attachments = append(out.Attachments, meeting)
	}
	out.Attachments = append(out.Attachments, previews(m, out.pics)...)
	if other.Blocks != nil {
		out.Attachments = append(out.Attachments, other)
	}
	if link, ok := recordingOf(m); ok && strings.Contains(link, ".sharepoint.com/") {
		out.Attachments = append(out.Attachments, recordingButton(m.ID))
	}
	if a, ok := importanceOf(m); ok {
		out.Attachments = append([]slack.Attachment{a}, out.Attachments...)
	}
	return out, false, true
}

var (
	callLength    = regexp.MustCompile(`<duration>([0-9.]+)</duration>`)
	recordingLink = regexp.MustCompile(`<a href="(https://[^"]+)"`)
)

// filesOf are the documents attached to a message. They stay where they are,
// in OneDrive or SharePoint: a click opens them in the browser.
func filesOf(m rawMessage) []slack.File {
	var list []struct {
		ID        string `json:"id"`
		FileName  string `json:"fileName"`
		Type      string `json:"fileType"`
		ObjectURL string `json:"objectUrl"`
		Info      struct {
			FileURL  string `json:"fileUrl"`
			ShareURL string `json:"shareUrl"`
		} `json:"fileInfo"`
		Look struct {
			URL    string  `json:"previewUrl"`
			Width  flexInt `json:"previewWidth"`
			Height flexInt `json:"previewHeight"`
		} `json:"filePreview"`
	}
	inner(m.Properties["files"], &list)
	var out []slack.File
	alike := map[string]int{}
	for _, f := range list {
		link := f.Info.ShareURL
		for _, l := range []string{f.Info.FileURL, f.ObjectURL} {
			if link == "" {
				link = l
			}
		}
		if f.FileName == "" || !safeURL(link) {
			continue
		}
		kind := strings.ToLower(orDefault(f.Type, strings.TrimPrefix(path.Ext(f.FileName), ".")))
		// the same one whatever its place, as another may leave before it
		key := m.ID + orDefault(f.ID, link) + f.FileName
		if alike[key]++; alike[key] > 1 {
			key += " " + strconv.Itoa(alike[key])
		}
		file := slack.File{ID: slackID("F", key), Name: f.FileName, Title: f.FileName, Filetype: kind, PrettyType: docType(kind),
			Mode: "external", IsExternal: true, ExternalType: "onedrive", URLPrivate: link, Permalink: link}
		playable(&file)
		if at := f.Look.URL; allowedMedia(at) || strings.HasPrefix(at, "data:image/") && len(at) < 1<<20 { // Teams' copy, for inline
			file.Thumb360, file.Thumb360W, file.Thumb360H = at, int(f.Look.Width), int(f.Look.Height)
		}
		out = append(out, file)
	}
	if link, ok := recordingOf(m); ok && InStorage(link) {
		name := say("Meeting recording", "Gravação da reunião")
		out = append(out, slack.File{ID: slackID("F", m.ID+"recording"), Name: name + ".mp4", Title: name, Filetype: "mp4", PrettyType: "MP4",
			Mode: "external", IsExternal: true, ExternalType: "onedrive", URLPrivate: link, Permalink: link})
	}
	return out
}

var target = regexp.MustCompile(`<target>([^<]+)</target>`)
var value = regexp.MustCompile(`(?s)<value>(.*?)</value>`)

var initiator = regexp.MustCompile(`<initiator>([^<]+)</initiator>`)

// activity reads the events Slack also shows: who came, who left, a new name or
// description.
func (m rawMessage) activity(out *Message) bool {
	if i := initiator.FindStringSubmatch(m.Content); i != nil {
		out.by = strings.TrimSpace(i[1])
	}
	people := func() {
		out.From = ""
		for _, t := range target.FindAllStringSubmatch(m.Content, -1) {
			if who := strings.TrimSpace(t[1]); strings.HasPrefix(who, "8:") && who != out.From && !slices.Contains(out.with, who) {
				if out.From != "" {
					out.with = append(out.with, out.From)
				}
				out.From = who
			}
		}
	}
	var change struct{ User, OldValue, NewValue string } // of a channel
	switch strings.TrimPrefix(m.MessageType, "ThreadActivity/") {
	case "AddMember":
		out.Event = "channel_join"
		people()
	case "DeleteMember":
		out.Event = "channel_leave"
		people()
	case "TopicUpdate":
		v := value.FindStringSubmatch(m.Content)
		if v == nil || strings.TrimSpace(v[1]) == "" {
			return false
		}
		out.Event, out.Content = "channel_name", html.UnescapeString(v[1])
		if out.by != "" {
			out.From = out.by
		}
	case "TopicTopicUpdated":
		if json.Unmarshal([]byte(m.Content), &change) != nil || change.NewValue == "" {
			return false
		}
		out.Event, out.From, out.was, out.Content = "channel_name", change.User, change.OldValue, change.NewValue
	case "TopicDescriptionUpdated":
		if json.Unmarshal([]byte(m.Content), &change) != nil {
			return false
		}
		out.Event, out.From, out.Content = "channel_purpose", change.User, change.NewValue
	default:
		return false
	}
	return strings.HasPrefix(out.From, "8:") || m.MessageType == "ThreadActivity/TopicUpdate"
}

const (
	openChats   = 30 // the DMs in the sidebar; the rest are in the DMs tab and in the search
	maxMeetings = 25
)

// tenant loads the teams, the recent chats and the people in them. It
// brings only each conversation's last message; the rest loads when opened.
func (r *Remote) tenant(ctx context.Context) (Tenant, error) {
	me, err := r.whoAmI(ctx)
	if err != nil {
		return Tenant{}, err
	}
	if r.csa == "" {
		if err := r.connect(ctx); err != nil {
			return Tenant{}, err
		}
	}
	var all struct {
		Teams   []rawTeam       `json:"teams"`
		Chats   []rawChat       `json:"chats"`
		Folders json.RawMessage `json:"conversationFolders"`
		Order   folderOrder     `json:"conversationFolderOrder"`
	}
	query := "/teams/users/me?isPrefetch=false&enableMembershipSummary=true"
	if err := r.do(ctx, "lista de conversas", "GET", audCSA, r.csa+"/api/v3"+query, nil, &all); err != nil {
		if errors.Is(err, errSignIn) {
			return Tenant{}, err
		}
		if err := r.do(ctx, "lista de conversas", "GET", audCSA, r.csa+"/api/v1"+query, nil, &all); err != nil {
			return Tenant{}, err
		}
	}
	self := "8:orgid:" + me.OID
	t := Tenant{Name: "Teams", Domain: "teams", Self: self, Messages: map[string][]Message{}, Unread: map[string]int{}, LastRead: map[string]int64{}, Huddles: map[string]underway{}}
	if _, d, ok := strings.Cut(me.Email, "@"); ok {
		name, _, _ := strings.Cut(d, ".")
		t.Domain = slug(name)
		t.Name = strings.ToUpper(name[:1]) + name[1:]
	}
	names := map[string]string{self: me.Name}
	var order []string
	see := func(mri, name string) {
		if !strings.HasPrefix(mri, "8:") && !strings.HasPrefix(mri, "28:") {
			return
		}
		if _, ok := names[mri]; !ok {
			names[mri] = ""
			order = append(order, mri)
		}
		if names[mri] == "" {
			names[mri] = name
		}
	}
	huddle := func(conv string, rs ...rawUnderway) {
		for _, r := range rs {
			if u, on := r.read(time.Now()); on && isGroup(conv) && u.until.After(t.Huddles[conv].until) {
				t.Huddles[conv] = u
				see(u.by, "")
			}
		}
	}
	last := func(conv string, m rawMessage, horizon flexInt, unread bool) {
		if msg, _, ok := m.message(); ok && m.ID != "" && rootOf(msg) == "" {
			t.Messages[conv] = []Message{msg}
			see(mriOf(m.From), m.IMDisplayName)
			for _, mri := range append(msg.others(), mriOf(msg.From)) { // an event's
				see(mri, "")
			}
			for _, f := range msg.forwards {
				see(f.Sender, "")
			}
		}
		if unread && horizon > 0 {
			t.LastRead[conv] = int64(horizon)
		}
	}
	t.Teams = teamsOf(all.Teams)
	hidden := map[string]bool{}
	for _, tm := range t.Teams {
		for _, c := range tm.Channels {
			hidden[c.ID] = c.Hidden
		}
	}
	for _, tm := range all.Teams {
		for _, c := range tm.Channels {
			if h, ok := hidden[c.ID]; ok && !h {
				huddle(c.ID, c.Huddles...)
				id, _ := strconv.ParseInt(c.Last.ID, 10, 64)
				last(c.ID, c.Last, c.Horizon.OriginalArrivalTime, id > int64(c.Horizon.OriginalArrivalTime) && mriOf(c.Last.From) != self)
			}
		}
	}
	sort.SliceStable(all.Chats, func(i, j int) bool { // ids are times of the same length
		return all.Chats[i].Last.ID > all.Chats[j].Last.ID
	})
	foldered := map[string]bool{}
	for _, f := range shownFolders(r.folders(ctx, all.Folders, all.Order)) {
		t.Folders = append(t.Folders, f)
		for _, c := range f.Convs {
			foldered[c] = true
		}
	}
	meetings, open := 0, 0
	for _, c := range all.Chats {
		chat, ok := c.chat(self)
		if !ok {
			continue
		}
		unread := c.IsRead != nil && !*c.IsRead
		if chat.Meeting && !foldered[c.ID] {
			if meetings++; meetings > maxMeetings {
				continue
			}
			chat.Open = !chat.Left
		} else if !chat.Left {
			// "hidden" isn't what it says: Teams sets it on every 1:1 chat
			open++
			chat.Open = open <= openChats || unread || foldered[c.ID]
		}
		for _, m := range chat.Members {
			see(m, "")
		}
		t.Chats = append(t.Chats, chat)
		if c.Huddle != nil {
			huddle(c.ID, *c.Huddle)
		}
		last(c.ID, c.Last, c.Horizon.OriginalArrivalTime, unread)
	}
	log.Printf("teams: %d chats, %d reuniões, %d seções", len(t.Chats)-min(meetings, maxMeetings), min(meetings, maxMeetings), len(t.Folders))
	t.Chats = append(t.Chats, Chat{ID: notesID, Members: []string{self}, Direct: true, Open: true})
	profiles, err := r.profiles(ctx, append([]string{self}, order...))
	if err != nil {
		var st statusError
		if !errors.As(err, &st) {
			return Tenant{}, err
		}
		log.Printf("teams: sem os perfis, uso os nomes das mensagens: %v", err)
	}
	for _, mri := range append([]string{self}, order...) {
		u := profiles[mri]
		u.MRI = mri
		if u.Name == "" {
			u.Name = names[mri]
		}
		if u.Name == "" {
			u.Name = unknownName
		}
		t.Users = append(t.Users, u)
	}
	return t, nil
}

// unknownName stands for someone the directory doesn't name (other
// organisations' people), until one of their messages does.
const unknownName = "Contato externo"

func (r *Remote) profiles(ctx context.Context, mris []string) (map[string]User, error) {
	out := map[string]User{}
	var ask []string
	for _, m := range mris {
		if strings.HasPrefix(m, "8:orgid:") {
			ask = append(ask, m)
		}
	}
	var mu sync.Mutex
	var all sync.WaitGroup
	var failed error
	for len(ask) > 0 {
		n := min(len(ask), 100)
		all.Add(1)
		go func(ask []string) {
			defer all.Done()
			got, err := r.someProfiles(ctx, ask)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failed = err
			}
			maps.Copy(out, got)
		}(ask[:n])
		ask = ask[n:]
	}
	all.Wait()
	if failed != nil {
		return nil, failed
	}
	return out, nil
}

func (r *Remote) someProfiles(ctx context.Context, ask []string) (map[string]User, error) {
	return r.profilesBy(ctx, ask, false)
}

// profilesBy is someProfiles, for addresses when mail is set. The answer
// doesn't say which address each person was asked by.
func (r *Remote) profilesBy(ctx context.Context, ask []string, mail bool) (map[string]User, error) {
	out := map[string]User{}
	var res struct {
		Value []struct{ MRI, DisplayName, JobTitle, Email, UserPrincipalName string }
	}
	q := "?isMailAddress=" + strconv.FormatBool(mail) + "&canBeSmtpAddress=false&enableGuest=true&includeIBBarredUsers=true&skypeTeamsInfo=true"
	if err := r.do(ctx, "perfis", "POST", audSpaces, r.mt+"/beta/users/fetchShortProfile"+q, ask, &res); err != nil {
		return nil, err
	}
	for _, p := range res.Value {
		u := User{MRI: p.MRI, Name: p.DisplayName, Title: p.JobTitle, Email: p.Email}
		if u.Email == "" {
			u.Email = p.UserPrincipalName
		}
		out[p.MRI] = u
	}
	return out, nil
}

type page struct {
	messages []rawMessage
	older    string // the next page's URL, "" at the end
}

func (r *Remote) messagesURL(conv, thread string, size int) string {
	if thread != "" {
		conv += ";messageid=" + thread
	}
	return r.chat + "/v1/users/ME/conversations/" + url.PathEscape(conv) + "/messages?view=msnp24Equivalent&startTime=1&pageSize=" + strconv.Itoa(size)
}

func (r *Remote) messages(ctx context.Context, target string) (page, error) {
	var res struct {
		Messages []rawMessage `json:"messages"`
		Metadata struct {
			BackwardLink string `json:"backwardLink"`
		} `json:"_metadata"`
	}
	if err := r.do(ctx, "mensagens", "GET", audIC3, target, nil, &res); err != nil {
		return page{}, err
	}
	p := page{messages: res.Messages}
	// the link may name the service's own host; the page may only ask Teams'
	if _, q, ok := strings.Cut(res.Metadata.BackwardLink, "?"); ok {
		path, _, _ := strings.Cut(target, "?")
		p.older = path + "?" + q
	}
	return p, nil
}

type rawConversation struct {
	ID         string     `json:"id"`
	Last       rawMessage `json:"lastMessage"`
	Properties struct {
		Horizon  string `json:"consumptionhorizon"`
		Bookmark string `json:"consumptionHorizonBookmark"`
		Alerts   string `json:"alerts"`
	} `json:"properties"`
}

// recent lists the conversations that changed last: with all, many of them
// and whether or not something changed since the last time.
func (r *Remote) recent(ctx context.Context, all bool) ([]rawConversation, error) {
	size := "25"
	if all {
		size = "100"
	}
	var res struct {
		Conversations []rawConversation `json:"conversations"`
	}
	// the page answers null when nothing changed since the last time, and
	// leaves out what isn't read here
	err := r.ask(ctx, request{what: "conversas recentes", method: "GET", aud: audIC3, url: r.chat + "/v1/users/ME/conversations?view=msnp24Equivalent&startTime=0&pageSize=" + size,
		pick: `(body) => {
			const list = (body.conversations || []).filter((c) => c.lastMessage && c.lastMessage.id)
				.map((c) => ({id: c.id, lastMessage: c.lastMessage, properties: (({consumptionhorizon, consumptionHorizonBookmark, alerts}) => ({consumptionhorizon, consumptionHorizonBookmark, alerts: alerts === undefined ? undefined : String(alerts)}))(c.properties || {})}));
			const now = JSON.stringify(list);
			if (window.__clackRecent === now && ` + size + ` === 25) return null;
			window.__clackRecent = now;
			return {conversations: list};
		}`}, &res)
	return res.Conversations, err
}

// chat reads one chat, for one that began after the start.
func (r *Remote) oneChat(ctx context.Context, conv string) (rawChat, error) {
	var c rawChat
	err := r.do(ctx, "chat", "GET", audCSA, r.csa+"/api/v1/teams/users/me/chats/"+url.PathEscape(conv), nil, &c)
	return c, err
}

// members are the people of a channel, at most a thousand of them.
func (r *Remote) members(ctx context.Context, conv string) ([]string, error) {
	all, _, err := r.everyone(ctx, conv)
	return all, err
}

// everyone is members, and whether there are more than could be read.
func (r *Remote) everyone(ctx context.Context, conv string) (all []string, more bool, err error) {
	return r.roster(ctx, conv, "User%7CAdmin%7CGuest")
}

// owners are the people of a team, or of a private channel, who run it.
func (r *Remote) owners(ctx context.Context, conv string) ([]string, error) {
	all, _, err := r.roster(ctx, conv, "Admin")
	return all, err
}

func (r *Remote) roster(ctx context.Context, conv, roles string) (out []string, more bool, err error) {
	base := r.chat + "/v1/threads/" + url.PathEscape(conv) + "/members?"
	query := "view=msnp24Equivalent&selectMemberRoles=" + roles + "&pageSize=200"
	for range 5 {
		var res struct {
			Members []struct {
				ID string `json:"id"`
			} `json:"members"`
			Next string `json:"nextLink"`
		}
		if err := r.do(ctx, "membros", "GET", audIC3, base+query, nil, &res); err != nil {
			return out, true, err
		}
		for _, m := range res.Members {
			out = append(out, m.ID)
		}
		_, next, ok := strings.Cut(res.Next, "?")
		if !ok || next == query { // a page that says it comes after itself isn't the last
			return out, ok, nil
		}
		query = next
	}
	return out, true, nil
}

// presence is who is available, by MRI.
func (r *Remote) presence(ctx context.Context, mris []string) (map[string]presence, error) {
	out := map[string]presence{}
	for len(mris) > 0 {
		n := min(len(mris), 500)
		var ask []obj
		for _, m := range mris[:n] {
			ask = append(ask, obj{"mri": m})
		}
		mris = mris[n:]
		var res []struct {
			MRI      string `json:"mri"`
			Presence struct {
				Availability string `json:"availability"`
				Activity     string `json:"activity"`
				Note         struct {
					Message string `json:"message"`
					Expiry  string `json:"expiry"`
					At      any    `json:"publishTime"` // none of it is worth losing everybody's presence
				} `json:"note"`
				Forced struct {
					Availability string `json:"availability"`
					Expiry       string `json:"expiry"`
				} `json:"forcedAvailability"`
				Calendar struct {
					Out  bool `json:"isOutOfOffice"`
					Note struct {
						Message string `json:"message"`
						Expiry  string `json:"expiry"`
					} `json:"outOfOfficeNote"`
				} `json:"calendarData"`
				Place struct {
					Location string `json:"location"`
				} `json:"workLocation"`
			} `json:"presence"`
		}
		err := r.ask(ctx, request{what: "presença", method: "POST", aud: audUPS, url: r.ups + "/v1/presence/getpresence/", body: ask,
			headers: upsHeaders()}, &res)
		if err != nil {
			return out, err
		}
		for _, p := range res {
			q := p.Presence
			one := presence{State: mergePresence(q.Availability, q.Activity), Note: noteText(q.Note.Message), Until: expiry(q.Note.Expiry), Noted: expiry(fmt.Sprint(q.Note.At)), Out: q.Calendar.Out, Back: expiry(q.Calendar.Note.Expiry),
				Reply: replyText(q.Calendar.Note.Message), Quiet: q.Availability == "DoNotDisturb", Focus: q.Activity == "Focusing"}
			one.Own.Place = map[string]string{"Office": "office", "Remote": "remote"}[q.Place.Location]
			if end := expiry(q.Forced.Expiry); slices.Contains(standings, q.Forced.Availability) && (end.IsZero() || time.Until(end) > 0) {
				one.Own.State, one.Own.Until = q.Forced.Availability, end
			}
			out[p.MRI] = one
		}
	}
	return out, nil
}
