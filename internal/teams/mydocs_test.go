package teams

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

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

// What Graph finds by what is inside a document has none of the words in its name.
// An author with the viewer's name inside theirs isn't the viewer.
func TestDocumentsByWhatIsInside(t *testing.T) {
	b, p, call := serveRemote(t)
	b.remote.me.Name = "Ana Lima"
	const item = `{"resource":{"id":"%s","name":"%s","webUrl":"https://contoso.sharepoint.com/sites/t/%[2]s","lastModifiedDateTime":"2026-03-01T10:00:00Z","createdBy":{"user":{"displayName":"%s","email":"%s"}}}}`
	hits := func(items ...string) string {
		return `{"value":[{"hitsContainers":[{"hits":[` + strings.Join(items, ",") + `]}]}]}`
	}
	p.set("/search/query", hits(fmt.Sprintf(item, "1", "plano.docx", "Bia", "bia@contoso.example"), fmt.Sprintf(item, "2", "metas.docx", "Mariana Lima", ""),
		fmt.Sprintf(item, "3", "notas.docx", "Ana Lima", b.remote.me.Email)))
	list := func(q string) string {
		var s []string
		for _, x := range call("search.modules.files", "module", "files", "search_context", "desktop_files_browser", "count", "50", "page", "1", "query", q)["items"].([]any) {
			s = append(s, x.(map[string]any)["name"].(string))
		}
		slices.Sort(s)
		return strings.Join(s, " ")
	}
	if got := list("orçamento type:documents"); got != "metas.docx notas.docx plano.docx" {
		t.Errorf("found %q", got)
	}
	if got := list("type:documents creator:<@" + demo.SelfID + ">"); got != "notas.docx" {
		t.Errorf("the viewer's: %q", got)
	}
}

// An answer that takes long says so, and is there when it is asked for again.
func TestDocumentsLate(t *testing.T) {
	was := docsHold
	docsHold = 50 * time.Millisecond
	defer func() { docsHold = was }()
	b, p, call := serveRemote(t)
	b.remote.me.Name = "Eu Mesmo"
	come := make(chan struct{})
	p.mu.Lock()
	p.hook = func(_, u, _ string, _ bool) (int, string) {
		if strings.HasSuffix(u, "/search/query") {
			<-come
			return 200, `{"value":[{"hitsContainers":[{"hits":[{"resource":{"id":"2","name":"metas.xlsx","webUrl":"https://contoso.sharepoint.com/sites/t/metas.xlsx","lastModifiedDateTime":"2026-03-01T10:00:00Z"}}]}]}]}`
		}
		return 0, ""
	}
	p.mu.Unlock()
	ask := func() (n int, late bool) {
		r := call("search.modules.files", "module", "files", "search_context", "desktop_files_browser", "count", "50", "page", "1", "query", "type:spreadsheets")
		late, _ = r["pagination"].(map[string]any)["late"].(bool)
		return len(r["items"].([]any)), late
	}
	if n, late := ask(); n != 0 || !late {
		t.Errorf("%d documents before the answer, late %v", n, late)
	}
	close(come)
	for end := time.Now().Add(5 * time.Second); ; {
		if n, late := ask(); n == 1 && !late {
			break
		}
		if time.Now().After(end) {
			t.Fatal("what was late never came")
		}
	}
}

// People come while a search looks for who made what.
func TestAuthorsWhilePeopleCome(t *testing.T) {
	b, _, _ := serveRemote(t)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := range 2000 {
			b.meet("8:orgid:p"+strconv.Itoa(i), "P")
		}
	}()
	for range 2000 {
		b.byEmail("nobody@contoso.example")
	}
	wg.Wait()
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
