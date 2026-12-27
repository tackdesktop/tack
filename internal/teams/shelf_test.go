package teams

import (
	"strings"
	"testing"
	"time"
)

func TestFilesOfTheChannelsFolder(t *testing.T) {
	b, p, call := serveRemote(t)
	ch, _ := b.idOf(generalConv)
	dm, _ := b.idOf(chatID)
	b.tenant.Teams[0].Group = "g1"
	p.set("conversations/19:t@thread.tacv2/messages", `{"messages":[{"id":"1700000005000","messagetype":"RichText/Html","content":"<p>veja</p>","from":"8:orgid:ana",
		"properties":{"files":"[{\"id\":\"1\",\"fileName\":\"plano.docx\",\"fileType\":\"docx\",\"objectUrl\":\"https://contoso.sharepoint.com/sites/t/plano.docx\"}]"}}]}`)
	p.set("/filesFolder", `{"id":"01ROOT","parentReference":{"driveId":"b!dr"}}`)
	p.set("/drives/b!dr/items/01ROOT/children", `{"value":[
		{"id":"1","name":"plano.docx","webUrl":"https://contoso.sharepoint.com/sites/t/Plano.docx?web=1","lastModifiedDateTime":"2026-02-01T10:00:00Z"},
		{"id":"2","name":"orcamento.xlsx","size":2048,"webUrl":"https://contoso.sharepoint.com/sites/t/orcamento.xlsx","lastModifiedDateTime":"2026-03-01T10:00:00Z","createdBy":{"user":{"id":"ana"}}},
		{"id":"3","name":"Atas","webUrl":"https://contoso.sharepoint.com/sites/t/Atas","lastModifiedDateTime":"2020-01-01T10:00:00Z","folder":{"childCount":2}},
		{"id":"4","name":"x.txt","webUrl":"javascript:alert(1)","lastModifiedDateTime":"2026-03-01T10:00:00Z"}]}`)
	list := func(ch, words string) []map[string]any {
		t.Helper()
		r := call("search.modules.files", "module", "files", "search_context", "desktop_files_channel_tab", "query", words+" in:<#"+ch+">", "count", "50", "page", "1")
		var out []map[string]any
		for _, x := range r["items"].([]any) {
			out = append(out, x.(map[string]any))
		}
		return out
	}
	names := func(l []map[string]any) string {
		var s []string
		for _, x := range l {
			s = append(s, x["name"].(string))
		}
		return strings.Join(s, " ")
	}
	got := list(ch, "")
	if names(got) != "orcamento.xlsx plano.docx Atas" {
		t.Fatalf("%q", names(got))
	}
	if x := got[0]; x["user"] != b.userID("8:orgid:ana") || x["size"] != 2048.0 || len(x["shares"].(map[string]any)) != 0 {
		t.Errorf("%v", x)
	}
	if len(got[1]["shares"].(map[string]any)) == 0 { // the posted one leads to its message
		t.Error("the posted file lost its message")
	}
	if s := names(list(ch, "orcamento")); s != "orcamento.xlsx" {
		t.Errorf("searching: %q", s)
	}
	if n := p.count("/children"); n != 1 {
		t.Errorf("the folder was read %d times", n)
	}
	hold := make(chan struct{}) // a folder that never answers doesn't hold the tab
	p.mu.Lock()
	p.hook = func(_, u, _ string, _ bool) (int, string) {
		if strings.Contains(u, "/filesFolder") {
			<-hold
		}
		return 0, ""
	}
	p.mu.Unlock()
	b.mu.Lock()
	b.shelves[ch].at = time.Time{}
	b.mu.Unlock()
	begun := time.Now()
	if s := b.onShelf(ch); len(s) != 3 || time.Since(begun) > shelfWait+3*time.Second {
		t.Errorf("%d files after %s", len(s), time.Since(begun))
	}
	close(hold)
	eventually(t, "the folder was never read behind", func() bool { b.mu.Lock(); defer b.mu.Unlock(); return b.shelves[ch].busy == nil })
	list(dm, "")
	if n := p.count("/filesFolder"); n != 2 {
		t.Errorf("a chat has no folder, and %d were asked", n)
	}
}
