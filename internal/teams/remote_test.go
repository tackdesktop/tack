package teams

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	rustyteams "github.com/some-du6e/clack/third_party/rusty-teams"
)

func TestAllowed(t *testing.T) {
	const h = "https://teams.cloud.microsoft"
	for _, c := range []struct {
		method, url string
		want        bool
	}{
		{"GET", h + "/api/chatsvc/br/v1/users/ME/conversations", true},
		{"GET", h + "/api/csa/amer/api/v3/teams/users/me", true},
		{"POST", h + authzPath, true},
		{"POST", h + "/api/mt/part/amer-03/beta/commands/com.microsoft.teamspace.inputextension.giphy/execute?version=1.0", true},
		{"POST", h + "/api/mt/part/amer-03/beta/commands/com.microsoft.teamspace.inputextension.other/execute?version=1.0", false},
		{"GET", "https://graph.microsoft.com/v1.0/drives/b!x/items/01/children?$top=200", true},
		{"GET", "https://graph.microsoft.com/v1.0/drives/b!x/items/01/content", false},
		{"GET", "https://contoso-my.sharepoint.com/_api/v2.1/shares/u!aHR0/driveItem?$select=id", true},
		{"GET", "https://contoso-my.sharepoint.com/_api/v2.1/drives/b!x/items/01/media/transcripts/t1/streamContent?format=json", true},
		{"GET", "https://contoso-my.sharepoint.com/_api/v2.1/drives/b!x/items/01/content", false},
		{"DELETE", "https://contoso-my.sharepoint.com/_api/v2.1/drives/b!x/items/01/media/transcripts/t1", false},
		{"GET", "https://sharepoint.com.evil.example/_api/v2.1/shares/u!aHR0/driveItem", false},
		{"POST", h + "/api/csa/amer/api/v1/chats/19%3Aa@unq.gbl.spaces/messages/languages/pt", true},
		{"POST", h + "/api/csa/amer/api/v1/teams/19%3At@thread.tacv2/channels/19%3Ac@thread.tacv2/1700000000000/messages/languages/zh-cht", true},
		{"POST", h + "/api/csa/amer/api/v1/chats/19%3Aa@unq.gbl.spaces/messages", false},
		{"POST", h + "/api/csa/amer/api/v1/chats/a/b/messages/languages/pt", false},
		{"POST", h + "/api/mt/amer/beta/users/fetchShortProfile?x=1", true},
		{"POST", h + "/api/chatsvc/br/v1/users/ME/conversations/19:a@thread.v2/messages", false},
		{"PUT", h + "/api/chatsvc/br/v1/users/ME/conversations/19:a/properties?name=consumptionhorizon", false},
		{"DELETE", h + "/api/chatsvc/br/v1/users/ME/conversations/19:a/messages/1", false},
		{"POST", h + "/api/chatsvc/x/beta/users/fetchShortProfile", false},
		{"GET", h + "/api/mt/../other", false},
		{"GET", "http://teams.cloud.microsoft/api/csa/", false},
		{"GET", "https://teams.cloud.microsoft.evil.example/api/csa/", false},
		{"GET", "https://graph.microsoft.com/v1.0/me", false},
	} {
		if got := allowed(c.method, c.url); got != c.want {
			t.Errorf("%s %s: %v, want %v", c.method, c.url, got, c.want)
		}
	}
}

// The page scripts must still be one expression once they are put together.
func TestFetchScript(t *testing.T) {
	s := rustyteams.Fetch()
	if strings.Contains(s, "__UNSEAL__") || strings.Contains(s, "__ASKS_FOR_SIGN_IN__") {
		t.Fatal("a placeholder is left")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node to parse the script with")
	}
	p := filepath.Join(t.TempDir(), "x.js")
	if err := os.WriteFile(p, []byte("const f = ("+s+");"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, "--check", p).CombinedOutput(); err != nil {
		t.Errorf("%v: %s", err, out)
	}
}

// fakePage answers the requests a Teams page would make.
type fakePage struct {
	drive func(ctx context.Context, out any) error // answers what is asked of SharePoint (mu)
	files map[string][]byte                        // what an address of a file answers
	// copies is the status Teams' own pictures answer with, when it isn't theirs
	copies int
	mu     sync.Mutex
	answer map[string]string // a part of the URL -> body
	asked  []string
	sent   []string // bodies
	went   []went   // the same, each with what was asked
	// hook, when set, answers first; status 0 leaves it to answer
	hook func(method, url, body string, fresh bool) (status int, answer string)
	// pages is what the service of previews tells of a link, after about
	pages map[string]string
	about time.Duration
	// version is the if-match of what is being asked
	version string
	// clip is a clip's bytes, as ranges or whole
	clip      []byte
	clipWhole bool
	// media is the service that takes clips
	media func(method, at string, headers map[string]string, body []byte) (status int, answer string)
	// docs is the pieces of the documents that were sent, as "from/total", and their bytes
	docs    []string
	doced   []byte
	docName string // what the drive calls a document, "Video.mp4" unless set
	// stored is the pictures sent to the service of media, which answers with storing
	stored  []storedPicture
	storing int
}

type went struct{ to, body string }

// lastOf is the body of the last request of method to an address that has part in it. What
// is read in the background meanwhile may come after it.
func (p *fakePage) lastOf(method, part string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := len(p.went) - 1; i >= 0; i-- {
		if to := p.went[i].to; (method == "" || strings.HasPrefix(to, method+" ")) && strings.Contains(to, part) {
			return p.went[i].body
		}
	}
	return ""
}

type storedPicture struct {
	reader, mode, name string
	data               []byte
}

// storedAs is the id the service of media gives a picture.
const storedAs = "0-novo-d1-aa"

var storeArgs = regexp.MustCompile(`const args = (\{"base":.*\});`)

var mediaArgs = regexp.MustCompile(`const args = (\{"at":.*\});`)

var docArgs = regexp.MustCompile(`const args = (\{"from":.*\});\s*const bytes = Uint8Array\.from\(atob\('([^']*)'\)`)

// takes answers what is sent to the service of media, and a document's pieces.
func (p *fakePage) takes(expr string, out any) (error, bool) {
	if m := storeArgs.FindStringSubmatch(expr); m != nil {
		var a struct{ Reader, Mode, Name string }
		if err := json.Unmarshal([]byte(m[1]), &a); err != nil {
			return err, true
		}
		_, b64, _ := strings.Cut(expr, "atob('")
		b64, _, _ = strings.Cut(b64, "'")
		body, _ := base64.StdEncoding.DecodeString(b64)
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.storing != 0 {
			return json.Unmarshal([]byte(`{"results":[{"status":`+strconv.Itoa(p.storing)+`,"body":null}]}`), out), true
		}
		p.stored = append(p.stored, storedPicture{a.Reader, a.Mode, a.Name, body})
		return json.Unmarshal([]byte(`{"results":[{"status":200,"body":{"id":"`+storedAs+`"}}]}`), out), true
	}
	if m := docArgs.FindStringSubmatch(expr); m != nil {
		var a struct{ From, Total int }
		if err := json.Unmarshal([]byte(m[1]), &a); err != nil {
			return err, true
		}
		body, _ := base64.StdEncoding.DecodeString(m[2])
		p.mu.Lock()
		defer p.mu.Unlock()
		p.docs = append(p.docs, strconv.Itoa(a.From)+"/"+strconv.Itoa(a.Total))
		p.doced = append(p.doced, body...)
		answer := "null"
		if a.From+len(body) == a.Total {
			name := orDefault(p.docName, "Video.mp4")
			answer = `{"id":"01DOC","name":"` + name + `","webDavUrl":"https://contoso-my.sharepoint.com/personal/a/` + name + `","eTag":"\"{0A0A0A0A-0000-0000-0000-000000000001},1\"","parentReference":{"driveId":"b!d"}}`
		}
		return json.Unmarshal([]byte(`{"results":[{"status":200,"body":`+answer+`}]}`), out), true
	}
	p.mu.Lock()
	media := p.media
	p.mu.Unlock()
	m := mediaArgs.FindStringSubmatch(expr)
	if media == nil || m == nil {
		return nil, false
	}
	var a struct {
		At, Method string
		Headers    map[string]string
	}
	if err := json.Unmarshal([]byte(m[1]), &a); err != nil {
		return err, true
	}
	_, rest, _ := strings.Cut(expr, "method: args.method, body: ")
	var body []byte
	if b64, ok := strings.CutPrefix(rest, "Uint8Array.from(atob('"); ok {
		b64, _, _ = strings.Cut(b64, "'")
		body, _ = base64.StdEncoding.DecodeString(b64)
	} else {
		s := ""
		_ = json.NewDecoder(strings.NewReader(rest)).Decode(&s)
		body = []byte(s)
	}
	status, answer := media(a.Method, a.At, a.Headers, body)
	if answer == "" {
		answer = "null"
	}
	return json.Unmarshal([]byte(`{"results":[{"status":`+strconv.Itoa(status)+`,"body":`+answer+`}]}`), out), true
}

var rangeRe = regexp.MustCompile(`from = (\d+), stop`)

var argsRe = regexp.MustCompile(`\)\((\{.*\})\);`)

func (p *fakePage) eval(ctx context.Context, expr string, out any) error {
	p.mu.Lock()
	drive := p.drive
	p.mu.Unlock()
	if drive != nil && strings.Contains(expr, "/driveItem") {
		return drive(ctx, out)
	}
	if err, ok := p.takes(expr, out); ok {
		return err
	}
	m := argsRe.FindStringSubmatch(expr)
	if _, link, ok := strings.Cut(expr, "asyncgw.teams.microsoft.com/urlp/v1/url/info?url="); ok {
		link, _, _ = strings.Cut(link, `"`)
		link, _ = url.QueryUnescape(link)
		p.mu.Lock()
		page, wait := p.pages[link], p.about
		p.asked = append(p.asked, "INFO "+link)
		p.mu.Unlock()
		time.Sleep(wait)
		if page == "" {
			return json.Unmarshal([]byte(`{"results":[{"status":404,"body":null}]}`), out)
		}
		if status, err := strconv.Atoi(page); err == nil {
			return json.Unmarshal([]byte(`{"results":[{"status":`+strconv.Itoa(status)+`,"body":null}]}`), out)
		}
		raw, _ := json.Marshal([]byte(page))
		return json.Unmarshal([]byte(`{"results":[{"status":200,"body":{"base64":`+string(raw)+`,"contentType":"application/json"}}]}`), out)
	}
	if at := rangeRe.FindStringSubmatch(expr); at != nil { // a clip's
		p.mu.Lock()
		defer p.mu.Unlock()
		p.asked = append(p.asked, "CLIP "+at[1])
		off, _ := strconv.Atoi(at[1])
		if p.clip == nil || off >= len(p.clip) && !p.clipWhole {
			return json.Unmarshal([]byte(`{"results":[{"status":`+map[bool]string{true: "404", false: "416"}[p.clip == nil]+`,"body":null}]}`), out)
		}
		part, left := p.clip, len(p.clip)
		if !p.clipWhole {
			part, left = p.clip[off:min(off+1000, len(p.clip))], len(p.clip)-off
		}
		raw, _ := json.Marshal(part)
		return json.Unmarshal([]byte(`{"results":[{"status":200,"body":{"base64":`+string(raw)+`,"whole":`+strconv.FormatBool(p.clipWhole)+`,"left":`+strconv.Itoa(left)+`}}]}`), out)
	}
	if strings.Contains(expr, "'skype_token '") && strings.Contains(expr, "/v1/objects/") { // a picture's
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.copies != 0 {
			return json.Unmarshal([]byte(`{"results":[{"status":`+strconv.Itoa(p.copies)+`,"body":null}]}`), out)
		}
		for at, data := range p.files {
			if strings.Contains(expr, at) {
				raw, _ := json.Marshal(data)
				return json.Unmarshal([]byte(`{"results":[{"status":200,"body":{"base64":`+string(raw)+`,"contentType":"image/png"}}]}`), out)
			}
		}
		if p.files != nil {
			return json.Unmarshal([]byte(`{"results":[{"status":404,"body":null}]}`), out)
		}
	}
	if m == nil && strings.Contains(expr, "credentials: 'omit'") { // a file's own address
		p.mu.Lock()
		defer p.mu.Unlock()
		for at, data := range p.files {
			if strings.Contains(expr, at) {
				raw, _ := json.Marshal(data)
				return json.Unmarshal([]byte(`{"results":[{"status":200,"body":{"base64":`+string(raw)+`,"contentType":""}}]}`), out)
			}
		}
		return json.Unmarshal([]byte(`{"results":[{"status":404,"body":null}]}`), out)
	}
	if m == nil {
		return json.Unmarshal([]byte(`{"OID":"me","Name":"Alex Exemplo","Email":"alex@contoso.example"}`), out)
	}
	var a struct {
		Requests []struct {
			URL, Method, Body string
			Headers           map[string]string
		}
		ForceRefresh bool
	}
	if err := json.Unmarshal([]byte(m[1]), &a); err != nil {
		return err
	}
	u, _ := url.PathUnescape(a.Requests[0].URL)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.asked = append(p.asked, a.Requests[0].Method+" "+u)
	p.sent = append(p.sent, a.Requests[0].Body)
	p.went = append(p.went, went{a.Requests[0].Method + " " + u, a.Requests[0].Body})
	p.version = a.Requests[0].Headers["if-match"]
	if p.hook != nil {
		if status, body := p.hook(a.Requests[0].Method, u, a.Requests[0].Body, a.ForceRefresh); status != 0 {
			return json.Unmarshal([]byte(`{"results":[{"status":`+strconv.Itoa(status)+`,"body":`+body+`}]}`), out)
		}
	}
	best := ""
	for k := range p.answer { // "METHOD part of the URL", or a part alone for reads
		method, part, ok := strings.Cut(k, " ")
		if !ok || !strings.Contains("POST PUT PATCH DELETE", method) {
			if method, part = "GET", k; a.Requests[0].Method == "POST" && !strings.Contains(u, "/messages") {
				method = "POST"
			}
		}
		if method == a.Requests[0].Method && strings.Contains(u, part) && len(k) > len(best) {
			best = k
		}
	}
	if best == "" {
		return json.Unmarshal([]byte(`{"results":[{"status":404,"body":null}]}`), out)
	}
	return json.Unmarshal([]byte(`{"results":[{"status":200,"body":`+p.answer[best]+`}]}`), out)
}

const chatID = "19:chat@unq.gbl.spaces"

func newFakePage() *fakePage {
	return &fakePage{answer: map[string]string{
		authzPath: `{"regionGtms":{"chatServiceAfd":"https://teams.microsoft.com/api/chatsvc/br","middleTier":"https://teams.microsoft.com/api/mt/part/amer-03","chatSvcAggAfd":"https://teams.microsoft.com/api/csa/amer"}}`,
		"/api/csa/amer/api/v3/teams/users/me": `{"teams":[{"id":"19:t@thread.tacv2","displayName":"Time","channels":[
				{"id":"19:t@thread.tacv2","displayName":"General","lastMessage":{"id":"1700000005000","messageType":"RichText/Html","content":"<p>c</p>","from":"8:orgid:ana"}},
				{"id":"19:x@thread.tacv2","displayName":"Escondido","isFavorite":false}]}],
			"conversationFolders":[{"id":"f1","name":"Minha seção","folderType":"UserCreated","conversationFolderItems":[]},{"id":"f2","folderType":"RecentChats"}],
			"chats":[{"id":"` + chatID + `","title":null,"isOneOnOne":true,"hidden":true,"isRead":false,"consumptionHorizon":{"originalArrivalTime":"1700000001000"},
				"members":[{"mri":"8:orgid:me"},{"mri":"8:orgid:ana"}],"lastMessage":{"id":"1700000002000","messageType":"RichText/Html","content":"<p>oi</p>","from":"8:orgid:ana"}},
				{"id":"19:m@thread.v2","title":"Reunião X","chatType":"meeting","members":[{"mri":"8:orgid:me"},{"mri":"8:live:fora"}],"lastMessage":{"id":"1700000000500","messageType":"ThreadActivity/AddMember"}},
				{"id":"48:notes","members":[]}]}`,
		"/beta/users/fetchShortProfile": `{"value":[{"mri":"8:orgid:ana","displayName":"Ana Modelo","email":"ana@contoso.example"}]}`,
		"conversations/" + chatID + "/messages": `{"messages":[
				{"id":"1700000002000","messagetype":"RichText/Html","content":"<p>oi</p>","from":"https://x/v1/users/ME/contacts/8:orgid:ana","conversationLink":"https://x/conversations/` + chatID + `","properties":{"edittime":"","emotions":"[{\"key\":\"like\",\"users\":[{\"mri\":\"8:orgid:me\",\"time\":1}]}]"}},
				{"id":"1700000001000","messagetype":"Text","content":"a < b","from":"https://x/contacts/8:orgid:me","conversationLink":"https://x/conversations/` + chatID + `","properties":{"files":"[{\"fileName\":\"a.pdf\",\"objectUrl\":\"https://contoso.example/a.pdf\"}]"}},
				{"id":"1700000000900","messagetype":"RichText/Html","content":"<p>x</p>","from":"8:orgid:ana","properties":{"deletetime":1700000000950}}]}`,
		"conversations/19:t@thread.tacv2/messages": `{"messages":[
				{"id":"1700000005000","messagetype":"RichText/Html","content":"<p>resposta</p>","from":"8:orgid:ana","conversationLink":"https://x/conversations/19:t@thread.tacv2;messageid=1700000004000"}]}`,
		"conversations/19:t@thread.tacv2;messageid=1700000004000/messages": `{"messages":[
				{"id":"1700000005000","messagetype":"RichText/Html","content":"<p>resposta</p>","from":"8:orgid:ana","conversationLink":"https://x/conversations/19:t@thread.tacv2;messageid=1700000004000"},
				{"id":"1700000004000","messagetype":"RichText/Html","content":"<p>raiz</p>","from":"8:orgid:novo","imdisplayname":"Nova Pessoa","conversationLink":"https://x/conversations/19:t@thread.tacv2;messageid=1700000004000"}]}`,
		"/v1/users/ME/conversations?": `{"conversations":[{"id":"` + chatID + `","lastMessage":{"id":"1700000002000"},"properties":{"consumptionhorizon":"1700000001000;1;1"}}]}`,
	}}
}

func serveRemote(t *testing.T) (*Bridge, *fakePage, func(string, ...string) map[string]any) {
	return serveRemoteAs(t, false)
}

func serveRemoteAs(t *testing.T, write bool) (*Bridge, *fakePage, func(string, ...string) map[string]any) {
	t.Helper()
	p := newFakePage()
	r := &Remote{page: p, write: write}
	tn, err := r.tenant(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b := New(tn, func(string, string, any) { t.Error("something was sent to Teams") })
	b.remote, b.WithAgent = r, true
	ln, err := Listen()
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Serve(ln); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	return b, p, func(method string, kv ...string) map[string]any {
		f := url.Values{}
		for i := 0; i+1 < len(kv); i += 2 {
			f.Set(kv[i], kv[i+1])
		}
		f.Set("token", b.Session().Creds().Token)
		res, err := http.PostForm(b.Session().FS.URL+"api/"+method, f)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var m map[string]any
		if err := json.NewDecoder(res.Body).Decode(&m); err != nil {
			t.Fatal(err)
		}
		return m
	}
}

func texts(m map[string]any) []string {
	var out []string
	for _, x := range m["messages"].([]any) {
		out = append(out, x.(map[string]any)["text"].(string))
	}
	return out
}

func TestRemote(t *testing.T) {
	b, p, call := serveRemote(t)
	if b.tenant.Name != "Contoso" || len(b.tenant.Teams[0].Channels) != 2 || len(b.tenant.Chats) != 3 {
		t.Errorf("tenant %q, %d channels, %d chats", b.tenant.Name, len(b.tenant.Teams[0].Channels), len(b.tenant.Chats))
	}
	dm := b.byConv[chatID]
	if got := strings.Join(texts(call("conversations.history", "channel", dm)), "|"); got != "oi|a &lt; b" {
		t.Errorf("chat: %q", got)
	}
	ims := call("client.counts")["ims"].([]any)[0].(map[string]any)
	if ims["mention_count"] != 1.0 {
		t.Errorf("unread: %v", ims)
	}
	// a reply whose post is older brings the whole thread
	ch := b.byConv["19:t@thread.tacv2"]
	if got := texts(call("conversations.history", "channel", ch)); strings.Join(got, "|") != "raiz" {
		t.Errorf("channel: %q", got)
	}
	if got := texts(call("conversations.replies", "channel", ch, "ts", "1700000004.000000")); strings.Join(got, "|") != "raiz|resposta" {
		t.Errorf("thread: %q", got)
	}
	if b.nameOf(b.userID("8:orgid:novo")) != "Nova Pessoa" {
		t.Error("the author of the root wasn't learned")
	}

	// live: a new message, an edit, and a read mark from another device
	ctx := context.Background()
	if err := b.poll(ctx, false); err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	p.answer["/v1/users/ME/conversations?"] = `{"conversations":[{"id":"` + chatID + `","lastMessage":{"id":"1700000009000"},"properties":{"consumptionhorizon":"1700000009000;1;1"}}]}`
	p.answer["conversations/"+chatID+"/messages"] = `{"messages":[
		{"id":"1700000009000","messagetype":"RichText/Html","content":"<p>nova</p>","from":"8:orgid:ana"},
		{"id":"1700000002000","messagetype":"RichText/Html","content":"<p>oi!</p>","from":"8:orgid:ana","properties":{"edittime":1700000003000}}]}`
	p.mu.Unlock()
	if err := b.poll(ctx, false); err != nil {
		t.Fatal(err)
	}
	if got := texts(call("conversations.history", "channel", dm)); len(got) != 3 || got[0] != "nova" || got[1] != "oi!" {
		t.Errorf("after the poll: %q", got)
	}
	if ims := call("client.counts")["ims"].([]any)[0].(map[string]any); ims["mention_count"] != 0.0 {
		t.Errorf("still unread: %v", ims)
	}
	for _, a := range p.asked {
		if m, u, _ := strings.Cut(a, " "); !allowed(m, strings.ReplaceAll(u, " ", "%20")) {
			t.Errorf("asked %s", a)
		}
	}
}

func TestReadOnly(t *testing.T) {
	b, _, call := serveRemote(t)
	dm := b.byConv[chatID]
	call("conversations.history", "channel", dm)
	for _, c := range [][]string{
		{"chat.postMessage", "channel", dm, "text", "x"},
		{"chat.update", "channel", dm, "ts", "1700000001.000000", "text", "x"},
		{"chat.delete", "channel", dm, "ts", "1700000001.000000"},
		{"reactions.add", "channel", dm, "timestamp", "1700000002.000000", "name", "heart"},
		{"files.getUploadURLExternal", "filename", "a", "length", "1"},
		{"conversations.leave", "channel", dm},
		{"users.setPresence", "presence", "away"},
	} {
		if r := call(c[0], c[1:]...); r["ok"] != false || r["error"] != "restricted_action" {
			t.Errorf("%s: %v", c[0], r)
		}
	}
	if r := call("conversations.mark", "channel", dm, "ts", "1700000002.000000"); r["ok"] != true {
		t.Errorf("a local read mark: %v", r)
	}
}

// Another program on the machine doesn't know the secret path.
func TestSecretPath(t *testing.T) {
	b, _, _ := serveRemote(t)
	u, _ := url.Parse(b.Session().FS.URL)
	for _, p := range []string{"/api/users.conversations", "/", "/x/api/auth.test"} {
		r, err := http.Get("http://" + u.Host + p)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusNotFound {
			t.Errorf("%s answered %d", p, r.StatusCode)
		}
	}
}
