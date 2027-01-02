package teams

import (
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/demo"
)

func resolveOne(int, string) string { return "U1" }

func TestToSlack(t *testing.T) {
	for _, c := range []struct{ name, in, text, block string }{
		{"formatting", `<p>a <strong>b</strong> <em>c</em></p>`, "a b c", `"style":{"bold":true}`},
		{"underline", `<p>a <u>b</u> <strong><u>c</u></strong></p>`, "a b c", `{"style":{"bold":true,"underline":true},"text":"c","type":"text"}`},
		{"paragraphs", `<p>um</p><p>dois</p>`, "um\ndois", ""},
		{"mention", `<p><span itemtype="` + mentionType + `" itemid="0">Ana</span> oi</p>`, "<@U1> oi", `"user_id":"U1"`},
		{"nested list", `<ul><li>a<ul><li>b</li></ul></li><li>c</li></ul>`, "• a\n• b\n• c", `"indent":1`},
		{"code", `<pre><code>a<br>  b</code></pre>`, "```a\n  b```", `rich_text_preformatted`},
		{"entities", `<p>1 &lt; 2 &amp; 3</p>`, "1 &lt; 2 &amp; 3", ""},
		{"bad link", `<p><a href="javascript:x">y</a></p>`, "y", ""},
		{"emoji image", `<p><img itemtype="` + emojiType + `" alt="😀"></p>`, "😀", ""},
	} {
		text, blocks := toSlack(c.in, resolveOne)
		if text != c.text {
			t.Errorf("%s: text %q, want %q", c.name, text, c.text)
		}
		if !strings.Contains(string(blocks), c.block) {
			t.Errorf("%s: blocks %s lack %s", c.name, blocks, c.block)
		}
	}
	_, blocks := toSlack(`<blockquote itemtype="`+replyType+`"><strong itemprop="mri">Ana</strong><p itemprop="preview">oi</p></blockquote><p>ok</p>`, nil)
	if s := string(blocks); !strings.Contains(s, "rich_text_quote") || !strings.Contains(s, `"text":"ok"`) {
		t.Errorf("quote: %s", s)
	}
}

// What the composer sends must come back from Teams' HTML unchanged.
func TestRoundTrip(t *testing.T) {
	const in = `[{"type":"rich_text","elements":[
		{"type":"rich_text_section","elements":[{"type":"text","text":"oi "},{"type":"user","user_id":"U1"},{"type":"text","text":" veja "},{"type":"text","text":"isto","style":{"bold":true}},{"type":"text","text":"ali","style":{"italic":true,"underline":true}},{"type":"text","text":" "},{"type":"link","url":"https://contoso.example/?a=1&b=2","text":"aqui"}]},
		{"type":"rich_text_list","style":"ordered","indent":0,"elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"um"}]},{"type":"rich_text_section","elements":[{"type":"text","text":"dois"}]}]},
		{"type":"rich_text_quote","elements":[{"type":"text","text":"citado"}]},
		{"type":"rich_text_preformatted","elements":[{"type":"text","text":"if a < b {\n  x()\n}"}]}]}]`
	content, ms := toTeams(json.RawMessage(in), "", func(string) (person, bool) { return person{MRI: "8:orgid:1", Name: "Ana"}, true }, emojiText)
	if len(ms) != 1 || ms[0].MRI != "8:orgid:1" {
		t.Fatalf("mentions: %+v", ms)
	}
	_, out := toSlack(content, resolveOne)
	var a, b any
	_ = json.Unmarshal([]byte(in), &a)
	_ = json.Unmarshal(out, &b)
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	if string(x) != string(y) {
		t.Errorf("round trip through %s\n got %s\nwant %s", content, y, x)
	}
}

type out struct{ method, path, body string }

func serve(t *testing.T) (*Bridge, chan out, func(string, ...string) map[string]any) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sent := make(chan out, 10)
	b := New(Fixture(time.Now()), func(m, p string, body any) {
		j, _ := json.Marshal(body)
		sent <- out{m, p, string(j)}
	})
	if err := b.Serve(ln); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	return b, sent, func(method string, kv ...string) map[string]any {
		f := url.Values{}
		for i := 0; i+1 < len(kv); i += 2 {
			f.Set(kv[i], kv[i+1])
		}
		f.Set("token", b.Session().Creds().Token)
		r, err := http.PostForm(b.Session().FS.URL+"api/"+method, f)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		var m map[string]any
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
			t.Fatal(err)
		}
		return m
	}
}

func TestWorkspace(t *testing.T) {
	b, _, call := serve(t)
	names := map[string]bool{}
	for _, c := range call("users.conversations")["channels"].([]any) {
		n, _ := c.(map[string]any)["name"].(string)
		names[n] = true
	}
	for _, n := range []string{"engenharia-geral", "vendas-geral", "deploys", "regras-de-negocio", "App da loja"} {
		if !names[n] {
			t.Errorf("no conversation %q in %v", n, names)
		}
	}
	ch := b.convNamed("engenharia-geral")
	msgs := call("conversations.history", "channel", ch)["messages"].([]any)
	if len(msgs) != 3 { // the replies stay in their thread
		t.Errorf("%d posts, want 3", len(msgs))
	}
	root := msgs[2].(map[string]any)
	if root["reply_count"] != 3.0 {
		t.Errorf("reply_count %v", root["reply_count"])
	}
	if rs := call("conversations.replies", "channel", ch, "ts", root["ts"].(string))["messages"].([]any); len(rs) != 4 {
		t.Errorf("%d messages in the thread, want 4", len(rs))
	}
}

func TestOutgoing(t *testing.T) {
	b, sent, call := serve(t)
	ch, bruno := b.convNamed("deploys"), b.userNamed("Bruno Amostra")
	blocks := `[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"user","user_id":"` + bruno + `"},{"type":"text","text":" ok"}]}]}]`
	r := call("chat.postMessage", "channel", ch, "text", "x", "blocks", blocks)
	if r["ok"] != true {
		t.Fatal(r)
	}
	next := func() out {
		select {
		case o := <-sent:
			return o
		case <-time.After(3 * time.Second):
			t.Fatal("nothing sent to Teams")
			return out{}
		}
	}
	o := next()
	if !strings.HasSuffix(o.path, "19:eng-deploys@thread.tacv2/messages") || !strings.Contains(o.body, "Bruno Amostra") || !strings.Contains(o.body, "mentions") {
		t.Errorf("post: %+v", o)
	}
	ts := r["ts"].(string)
	call("chat.postMessage", "channel", ch, "text", "resposta", "thread_ts", ts)
	if o := next(); !strings.Contains(o.path, ";messageid="+teamsID(ts)+"/messages") {
		t.Errorf("reply: %+v", o)
	}
	call("reactions.add", "channel", ch, "timestamp", ts, "name", "heart")
	if o := next(); o.method != "PUT" || !strings.Contains(o.body, `"key":"heart"`) {
		t.Errorf("reaction: %+v", o)
	}
}

func TestReactionKeys(t *testing.T) {
	b := New(Fixture(time.Now()), nil)
	for _, n := range []string{"+1", "heart", "rocket", "tada", "eyes"} {
		k, ok := b.reactionKey(n)
		if !ok {
			t.Errorf("%s has no key", n)
			continue
		}
		if back, _ := b.reactionName(k); back != n {
			t.Errorf("%s -> %s -> %s", n, k, back)
		}
	}
	if demo.SelfID != b.userID(b.tenant.Self) {
		t.Error("the viewer isn't fakeslack's self")
	}
}

// The window tells the bridge when it is in front, with a tenant or without.
func TestFocusWithoutTeams(t *testing.T) {
	b := New(Fixture(time.Now()), nil)
	b.Focus(true)
	b.Focus(false)
	time.Sleep(20 * time.Millisecond) // what it starts would crash here
}
