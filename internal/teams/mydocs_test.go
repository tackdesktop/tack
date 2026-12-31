package teams

import (
	"strings"
	"testing"

	"github.com/some-du6e/clack/internal/demo"
)

func TestDocumentsPage(t *testing.T) {
	b, p, call := serveRemote(t)
	b.remote.me.Name = "Eu Mesmo"
	dm, _ := b.idOf(chatID)
	p.set("conversations/"+chatID+"/messages", `{"messages":[{"id":"1700000005000","messagetype":"RichText/Html","content":"<p>veja</p>","from":"8:orgid:ana",
		"properties":{"files":"[{\"id\":\"1\",\"fileName\":\"plano.docx\",\"fileType\":\"docx\",\"objectUrl\":\"https://contoso.sharepoint.com/sites/t/plano.docx\"}]"}}]}`)
	p.set("/search/query", `{"value":[{"hitsContainers":[{"total":4,"hits":[
		{"resource":{"id":"1","name":"plano.docx","webUrl":"https://contoso.sharepoint.com/sites/t/Plano.docx","lastModifiedDateTime":"2023-11-14T10:00:00Z","createdBy":{"user":{"displayName":"Ana"}}}},
		{"resource":{"id":"2","name":"metas.xlsx","size":2048,"webUrl":"https://contoso.sharepoint.com/sites/t/metas.xlsx","lastModifiedDateTime":"2026-03-01T10:00:00Z"}},
		{"resource":{"id":"3","name":"aula.pptx","webUrl":"https://contoso.sharepoint.com/sites/t/aula.pptx","lastModifiedDateTime":"2020-03-01T10:00:00Z"}},
		{"resource":{"id":"4","name":"x.txt","webUrl":"javascript:alert(1)","lastModifiedDateTime":"2026-03-01T10:00:00Z"}}]}]}]}`)
	if _, err := b.load(dm, false); err != nil {
		t.Fatal(err)
	}
	const all = "type:lists type:quip type:documents type:spreadsheets type:presentations type:pdfs"
	list := func(kv ...string) string {
		t.Helper()
		r := call("search.modules.files", append([]string{"module", "files", "search_context", "desktop_files_browser", "count", "50", "page", "1"}, kv...)...)
		var s []string
		for _, x := range r["items"].([]any) {
			m := x.(map[string]any)
			s = append(s, m["name"].(string))
			if m["name"] == "metas.xlsx" && (m["channels"] != nil || m["user"] != demo.SelfID) {
				t.Errorf("%v", m)
			}
		}
		return strings.Join(s, " ")
	}
	for _, c := range []struct{ query, others, want string }{
		{all, "0", "metas.xlsx plano.docx aula.pptx"}, // the one a message has shows once
		{"type:lists type:quip type:documents creator:<@" + demo.SelfID + ">", "0", "metas.xlsx aula.pptx"},
		{"type:lists type:quip type:documents", "1", "plano.docx"},
		{"type:presentations", "0", "aula.pptx"},
	} {
		if got := list("query", c.query, "shared_with_you", c.others); got != c.want {
			t.Errorf("%s (shared %s): %q, want %q", c.query, c.others, got, c.want)
		}
	}
	if n := p.count("/search/query"); n != 1 {
		t.Errorf("asked %d times for the same documents", n)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, a := range p.asked {
		if strings.HasSuffix(a, "/search/query") && !strings.Contains(p.sent[i], `isDocument=true AND Author:\"Eu Mesmo\"`) {
			t.Errorf("asked %s", p.sent[i])
		}
	}
}

func TestDocsQuery(t *testing.T) {
	for _, c := range []struct {
		words, name string
		mine        bool
		want        string
	}{
		{"", "Ana Modelo", true, `isDocument=true AND Author:"Ana Modelo"`},
		{"relatório anual", "", false, `isDocument=true AND "relatório*" AND "anual*"`},
		{`x" OR path:"https://a`, "", false, `isDocument=true AND "x*" AND "OR*" AND "path*" AND "https*" AND "a*"`},
		{"", `A" OR "B`, true, `isDocument=true AND Author:"A OR B"`},
		{`"()`, "", false, ""}, {"", "", true, ""},
	} {
		if got := docsQuery(c.words, c.mine, c.name); got != c.want {
			t.Errorf("%q, %q: %s, want %s", c.words, c.name, got, c.want)
		}
	}
	if !allowedGraph("POST", graph+"/search/query", false) || allowedGraph("POST", graph+"/search/query?x=1", false) || allowedGraph("GET", graph+"/search/query", true) {
		t.Error("what may be asked")
	}
}
