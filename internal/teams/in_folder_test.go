package teams

import (
	"context"
	"strings"
	"testing"
)

// A channel's folder opens level by level: the folders first, more when asked for, and a
// search of what is below.
func TestInFolder(t *testing.T) {
	b, p, _ := serveRemote(t)
	ch, _ := b.idOf(generalConv)
	dm, _ := b.idOf(chatID)
	b.tenant.Teams[0].Group = "g1"
	p.set("/filesFolder", `{"id":"01ROOT","webUrl":"https://contoso.sharepoint.com/sites/t/Geral","parentReference":{"driveId":"b!dr"}}`)
	var asked []string
	p.mu.Lock()
	p.hook = func(method, u, _ string, _ bool) (int, string) {
		if !strings.Contains(u, "/drives/") {
			return 0, ""
		}
		asked = append(asked, method+" "+u)
		switch {
		case strings.Contains(u, "skiptoken"):
			return 200, `{"value":[{"id":"9","name":"z.txt","webUrl":"https://contoso.sharepoint.com/z.txt"}]}`
		case strings.Contains(u, "/search("):
			return 200, `{"value":[{"id":"7","name":"ata d'água.docx","webUrl":"https://contoso.sharepoint.com/a.docx"},{"id":"3","name":"Atas","webUrl":"https://contoso.sharepoint.com/Atas","folder":{"childCount":2},"parentReference":{"id":"01ROOT"}},
				{"id":"5","name":"2026","webUrl":"https://contoso.sharepoint.com/Atas/2026","folder":{"childCount":1},"parentReference":{"id":"3"}}]}`
		case strings.Contains(u, "/items/3/"):
			return 200, `{"value":[]}`
		}
		return 200, `{"@odata.nextLink":"https://other.example/v1.0/drives('b!dr')/items('01ROOT')/children?$top=200&$skiptoken=abc","value":[
			{"id":"1","name":"Acordo.docx","size":10,"webUrl":"https://contoso.sharepoint.com/Acordo.docx","lastModifiedDateTime":"2026-02-01T10:00:00Z","createdBy":{"user":{"id":"me"}},"lastModifiedBy":{"user":{"id":"ana"}}},
			{"id":"3","name":"Atas","webUrl":"https://contoso.sharepoint.com/Atas","folder":{"childCount":2}},
			{"id":"4","name":"x.txt","webUrl":"javascript:alert(1)"}]}`
	}
	p.mu.Unlock()
	ctx := context.Background()
	read := func(id, words, next string) (names, more, web string) {
		t.Helper()
		l, more, web, err := b.InFolder(ctx, ch, id, words, next)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range l {
			n := e.File.Name
			if e.Folder {
				n += "/"
			}
			out = append(out, n)
		}
		return strings.Join(out, " "), more, web
	}
	names, more, web := read("", "", "")
	if names != "Atas/ Acordo.docx" || more == "" || web != "https://contoso.sharepoint.com/sites/t/Geral" {
		t.Errorf("%q, more %q, at %q", names, more, web)
	}
	l, _, _, _ := b.InFolder(ctx, ch, "", "", "")
	if l[0].Inside != 2 || l[0].ID != "3" || l[0].File.Filetype != "folder" || l[1].File.User != b.userID("8:orgid:ana") {
		t.Errorf("%+v", l)
	}
	if names, more, _ = read("", "", more); names != "z.txt" || more != "" {
		t.Errorf("then %q, more %q", names, more)
	}
	if last := asked[len(asked)-1]; last != "GET https://graph.microsoft.com/v1.0/drives/b!dr/items/01ROOT/children?$top=200&$skiptoken=abc" {
		t.Errorf("more was asked of %s", last)
	}
	if names, _, web = read("3", "", ""); names != "" || web != "" {
		t.Errorf("inside: %q at %q", names, web)
	}
	if names, _, _ = read("", "ata d'água / x", ""); names != "ata d'água.docx Atas/ 2026/" {
		t.Errorf("found %q", names)
	}
	if last := asked[len(asked)-1]; !strings.Contains(last, "GET https://graph.microsoft.com/v1.0/drives/b!dr/items/01ROOT/search(q='ata d''água x')?") {
		t.Errorf("searched at %s", last)
	}
	if l, _, _, _ = b.InFolder(ctx, ch, "", "2026", ""); l[0].Below || l[1].Below || !l[2].Below {
		t.Errorf("where they were found: %+v", l)
	}
	if n := p.count("/filesFolder"); n != 1 {
		t.Errorf("the channel's folder was asked for %d times", n)
	}
	n := len(asked)
	if _, _, _, err := b.InFolder(ctx, dm, "", "", ""); err == nil {
		t.Error("a chat's was read")
	}
	if len(asked) != n {
		t.Errorf("asked %v", asked[n:])
	}
}

func TestFolderAddresses(t *testing.T) {
	const d = graph + "/drives/b!d/items/1/"
	for u, want := range map[string]bool{
		d + "children?$top=5":               true,
		d + "search(q='a')?$top=5":          true,
		d + "search(q='a''b%20c')":          true,
		d + "search%28q=%27a%27%29":         true,
		d + "search(q='a')/x":               false,
		d + "search(q='a'":                  false,
		d + "delta":                         false,
		graph + "/me/drive/search(q='a')":   false,
		d + "../../../me/search(q='a')":     false,
		"https://x.example/drives/1/items/": false,
	} {
		if got := allowedGraph("GET", u, false); got != want {
			t.Errorf("%s: %v", u, got)
		}
	}
	for _, m := range []string{"POST", "PATCH", "DELETE", "PUT"} {
		if allowedGraph(m, d+"search(q='a')", true) {
			t.Errorf("%s goes", m)
		}
	}
}

// Every folder of the made up tenant says how much it has, and has it.
func TestMadeUpFolder(t *testing.T) {
	n := 0
	var walk func(id string)
	walk = func(id string) {
		for _, e := range madeUpFolder(id, "") {
			n++
			if in := madeUpFolder(e.ID, ""); e.Folder && len(in) != e.Inside {
				t.Errorf("%s has %d, and says %d", e.ID, len(in), e.Inside)
			}
			if e.Folder {
				walk(e.ID)
			}
		}
	}
	walk("")
	if all := len(madeUpFolder("", ".")) + 3; n != all {
		t.Errorf("walked %d of %d", n, all)
	}
}
